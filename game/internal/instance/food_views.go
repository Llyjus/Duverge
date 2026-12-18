package instance

import (
	"game/internal/consumption"
	"game/internal/economy"
	"game/internal/production"
	"game/internal/visibility"
	"maps"
	"slices"
)

type foodRate struct {
	Amount     int64 `json:"amount"`
	IntervalMS int64 `json:"interval_ms"`
}

// Full-cycle rates at current staffing, never forecasts or a report of
// another player's partial work, exact schedule or worker assignments.
func (i *GameInstance) foodFields(user string, allowed visibility.Mask, fields map[string]any) {
	if allowed&visibility.FoodDebt != 0 {
		fields["food_debt"] = i.private.Wallets[user].FoodDebt
	}
	s, active := i.private.Consumption[user]
	if !active {
		return
	}
	if allowed&visibility.FoodConsumption != 0 {
		var l consumption.Ledger
		if err := s.add(&l, i.gameplay[user], s.Interval); err == nil {
			if amount, err := l.Amount(); err == nil {
				fields["food_consumption"] = foodRate{amount, s.Interval.Milliseconds()}
			}
		}
	}
	if allowed&(visibility.FoodProduction|visibility.OreProduction) == 0 {
		return
	}
	prod := i.productionFor(user)
	var l production.Ledger
	reserves := map[int]int64{}
	for n, w := range i.private.Events.Sites {
		if w.OwnerID != user || !i.knowledge[user].Fog.CanUse(i.board, i.position(n)) {
			continue
		}
		id, base, left := resourceAt(i.board.Tiles[n], prod.Rates)
		if id == economy.Food && allowed&visibility.FoodProduction == 0 || id != economy.Food && allowed&visibility.OreProduction == 0 {
			continue
		}
		reserves[n] = left
		if err := l.Add(n, id, base, prod.Interval, prod.Interval, prod.factors(n, w.CharacterID)...); err != nil {
			return
		}
	}
	amounts, err := l.Settle(reserves)
	if err != nil {
		return
	}
	totals := map[economy.ID]int64{}
	for n, q := range amounts {
		id, _, _ := resourceAt(i.board.Tiles[n], prod.Rates)
		totals[id] += q
	}
	if allowed&visibility.FoodProduction != 0 {
		fields["food_production"] = foodRate{totals[economy.Food], prod.Interval.Milliseconds()}
	}
	if allowed&visibility.OreProduction != 0 {
		fields["ore_production"] = map[string]foodRate{"origin_ore": {totals[economy.OriginOre], prod.Interval.Milliseconds()}, "crystal_ore": {totals[economy.CrystalOre], prod.Interval.Milliseconds()}}
	}
}
func (s productionState) factors(n int, id string) []int {
	mods := slices.Collect(maps.Values(s.Modifiers))
	if pct, ok := s.TilePercent[n]; ok {
		mods = append(mods, pct)
	}
	if pct, ok := s.Efficiency[id]; ok {
		mods = append(mods, pct)
	}
	return mods
}
