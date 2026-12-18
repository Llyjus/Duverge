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
	if allowed&visibility.FoodProduction == 0 {
		return
	}
	prod := i.productionFor(user)
	var l production.Ledger
	factors := slices.Collect(maps.Values(prod.Modifiers))
	for n, w := range i.private.Events.Sites {
		if w.OwnerID != user || !i.board.Tiles[n].InfiniteCrop || !i.knowledge[user].Fog.CanUse(i.board, i.position(n)) {
			continue
		}
		mods := factors
		if pct, ok := prod.TilePercent[n]; ok {
			mods = append(mods, pct)
		}
		if pct, ok := prod.Efficiency[w.CharacterID]; ok {
			mods = append(mods, pct)
		}
		if err := l.Add(n, economy.Food, prod.Rates.Food, prod.Interval, prod.Interval, mods...); err != nil {
			return
		}
	}
	amounts, err := l.Settle(nil)
	if err != nil {
		return
	}
	var total int64
	for _, n := range amounts {
		total += n
	}
	fields["food_production"] = foodRate{total, prod.Interval.Milliseconds()}
}
