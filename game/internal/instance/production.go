package instance

import (
	"game/internal/character"
	"game/internal/economy"
	"game/internal/player"
	"game/internal/production"
	"game/internal/scheduler"
	"game/internal/tile"
	"maps"
	"slices"
	"time"
	"unicode/utf8"
)

// Collection follows scouting and precedes fog resets at equal deadlines.
const productionPrefix = "game/production/"
const defaultProductionInterval = 10 * time.Second

type productionState struct {
	Cycle       production.Cycle
	Interval    time.Duration
	Rates       production.Rates
	Last        time.Time
	Work        production.Ledger
	Modifiers   map[string]int
	Efficiency  map[string]int
	TilePercent map[int]int
}

func (i *GameInstance) productionFor(user string) productionState {
	if s, ok := i.private.Production[user]; ok {
		return s
	}
	return productionState{Interval: defaultProductionInterval, Rates: production.Defaults()}
}

func (i *GameInstance) startProduction(user string, now time.Time) error {
	s := i.productionFor(user)
	if !s.Last.IsZero() {
		return nil
	}
	task := scheduler.Task{ID: productionPrefix + user, Type: "production", OwnerType: scheduler.Player, OwnerID: user, Interval: s.Interval, Recurring: true}
	if err := i.tasks.Register(task, now); err != nil {
		return err
	}
	s.Last = now.UTC()
	s.Cycle.Start = s.Last
	i.private.Production[user] = s
	return nil
}

func resourceAt(t tile.Tile, r production.Rates) (economy.ID, int64, int64) {
	switch {
	case t.InfiniteCrop:
		return economy.Food, r.Food, 0
	case t.Mine.OriginOre > 0:
		return economy.OriginOre, r.OriginOre, t.Mine.OriginOre
	case t.Mine.CrystalOre > 0:
		return economy.CrystalOre, r.CrystalOre, t.Mine.CrystalOre
	}
	return 0, 0, 0
}

// Charge elapsed work using the old assignment and multipliers before
// changing them. The ledger is copy-on-write across transaction snapshots.
func (i *GameInstance) accrue(user string, at time.Time) error {
	s := i.productionFor(user)
	if s.Last.IsZero() || at.Equal(s.Last) {
		return nil
	}
	elapsed := at.Sub(s.Last)
	// During legacy recovery, old fog and exploration events may predate
	// the first production clock. No work was earned before migration.
	if elapsed < 0 {
		return nil
	}
	if elapsed > s.Interval {
		return ErrInvalidState
	}

	s.Work = s.Work.Clone()
	working := map[string]bool{}
	for _, c := range i.gameplay[user].Roster() {
		if c.Status == character.Working {
			working[c.ID] = true
		}
	}
	for n, w := range i.private.Events.Sites {
		if !s.Cycle.Sites[n] || w.OwnerID != user || !working[w.CharacterID] {
			continue
		}
		id, base, _ := resourceAt(i.board.Tiles[n], s.Rates)
		mods := s.factors(n, w.CharacterID)
		if id == economy.Food {
			mods = append(mods, i.board.Tiles[n].Crop.Percent())
		}
		if err := s.Work.Add(n, id, base, elapsed, s.Interval, mods...); err != nil {
			return err
		}
	}
	s.Last = at.UTC()
	i.private.Production[user] = s
	return nil
}

func (i *GameInstance) hasSite(user string) bool {
	for _, w := range i.private.Events.Sites {
		if w.OwnerID == user {
			return true
		}
	}
	return false
}

func (i *GameInstance) collect(user string, at time.Time, undo mineUndo) error {
	if err := i.accrue(user, at); err != nil {
		return err
	}
	s := i.private.Production[user]
	for n := range s.Work.Cells() {
		if !s.Cycle.Sites[n] || !i.siteWorking(user, n) {
			s.Work = s.Work.Clone()
			s.Work.Discard(n)
		}
	}
	cells := s.Work.Cells()
	remaining := map[int]int64{}
	for n, id := range cells {
		if id != economy.Food {
			_, _, remaining[n] = resourceAt(i.board.Tiles[n], s.Rates)
		}
	}
	yields, err := s.Work.Settle(remaining)
	if err != nil {
		return err
	}
	w := i.private.Wallets[user]
	for _, n := range slices.Sorted(maps.Keys(yields)) {
		amount := yields[n]
		if amount == 0 {
			continue
		}
		if score := i.score(user); score != nil {
			score.Production[cells[n]-1] += amount
		}
		if cells[n] == economy.Food {
			if err := w.creditFood(amount); err != nil {
				return err
			}
			continue
		}
		if err := w.Resources.Add(cells[n], amount); err != nil {
			return err
		}
		next := i.board.Tiles[n].Mine
		if cells[n] == economy.OriginOre {
			next.OriginOre -= amount
		} else {
			next.CrystalOre -= amount
		}
		if err := i.changeMine(n, next, undo, at); err != nil {
			return err
		}
	}
	i.private.Wallets[user] = w
	s.Work = production.Ledger{}
	s.Cycle = production.Cycle{}
	if i.hasSite(user) {
		s.Cycle.Start = at.UTC()
		s.Cycle.Sites = map[int]bool{}
		for n := range i.private.Events.Sites {
			if i.siteWorking(user, n) {
				s.Cycle.Sites[n] = true
			}
		}
	} else {
		if err := i.tasks.Cancel(productionPrefix + user); err != nil {
			return err
		}
		s.Last = time.Time{}
	}
	i.private.Production[user] = s
	// One atomic shortage decision, even if a batch ends at this tick.
	id := consumptionPrefix + user
	if t, ok := i.tasks.Get(id); ok && t.Due.Equal(at) {
		if err := i.tasks.Advance(id, at); err != nil {
			return err
		}
		return i.consume(user, at)
	}
	return i.syncFood(user, at)
}

func (i *GameInstance) GetProductionInterval(user string) (time.Duration, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if i.gameplay[user].Status() != player.Active {
		return 0, false
	}
	return i.productionFor(user).Interval, true
}

func (i *GameInstance) editProduction(user string, edit func(*productionState, time.Time) error) error {
	return i.privateEdit(user, func(now time.Time) error {
		if err := i.accrue(user, now); err != nil {
			return err
		}
		s := i.productionFor(user)
		if err := edit(&s, now); err != nil {
			return err
		}
		i.private.Production[user] = s
		return nil
	})
}

func (i *GameInstance) SetProductionInterval(user string, d time.Duration) error {
	if d < time.Millisecond {
		return ErrInvalidState
	}
	return i.editProduction(user, func(s *productionState, now time.Time) error {
		if !s.Last.IsZero() {
			if err := i.tasks.UpdateInterval(productionPrefix+user, d, now); err != nil {
				return err
			}
		}
		s.Interval = d
		return nil
	})
}

func (i *GameInstance) SetProductionRates(user string, r production.Rates) error {
	if !r.Valid() {
		return ErrInvalidState
	}
	return i.editProduction(user, func(s *productionState, _ time.Time) error { s.Rates = r; return nil })
}

func validProductionPercent(v int) bool { return v >= 0 && v <= 100000 }

func (i *GameInstance) SetProductionTileMultiplier(user string, p tile.Position, pct int) error {
	if !validProductionPercent(pct) {
		return ErrInvalidState
	}
	return i.editProduction(user, func(s *productionState, _ time.Time) error {
		t, ok := i.board.At(p)
		if !ok || (!t.InfiniteCrop && t.Mine == (tile.Deposit{})) {
			return ErrInvalidState
		}
		s.TilePercent = maps.Clone(s.TilePercent)
		if s.TilePercent == nil {
			s.TilePercent = map[int]int{}
		}
		s.TilePercent[i.cell(p)] = pct
		return nil
	})
}

func (i *GameInstance) SetProductionEfficiency(user, id string, pct int) error {
	if !validProductionPercent(pct) {
		return ErrInvalidState
	}
	return i.editProduction(user, func(s *productionState, _ time.Time) error {
		for _, c := range i.gameplay[user].Roster() {
			if c.ID == id && c.Template.Profession == character.Production {
				s.Efficiency = maps.Clone(s.Efficiency)
				if s.Efficiency == nil {
					s.Efficiency = map[string]int{}
				}
				s.Efficiency[id] = pct
				return nil
			}
		}
		return ErrInvalidState
	})
}
func (i *GameInstance) AddProductionModifier(user, source string, pct int) error {
	if source == "" || !utf8.ValidString(source) || !validProductionPercent(pct) {
		return ErrInvalidState
	}
	return i.editProduction(user, func(s *productionState, _ time.Time) error {
		s.Modifiers = maps.Clone(s.Modifiers)
		if s.Modifiers == nil {
			s.Modifiers = map[string]int{}
		}
		s.Modifiers[source] = pct
		return nil
	})
}
func (i *GameInstance) RemoveProductionModifier(user, source string) error {
	return i.editProduction(user, func(s *productionState, _ time.Time) error {
		if _, ok := s.Modifiers[source]; !ok {
			return ErrInvalidState
		}
		s.Modifiers = maps.Clone(s.Modifiers)
		delete(s.Modifiers, source)
		return nil
	})
}

func (i *GameInstance) restoreProduction(now time.Time, expected map[string]bool) error {
	if i.private.Production == nil {
		i.private.Production = map[string]productionState{}
		for _, w := range i.private.Events.Sites {
			if i.gameplay[w.OwnerID].Status() == player.Active {
				if err := i.startProduction(w.OwnerID, now); err != nil {
					return err
				}
			}
		}
	}
	for user, s := range i.private.Production {
		if i.gameplay[user].Status() != player.Active || !s.Rates.Valid() || s.Interval < time.Millisecond || !s.Work.Valid() {
			return ErrInvalidState
		}
		for n, v := range s.TilePercent {
			if n < 0 || n >= len(i.board.Tiles) || !validProductionPercent(v) {
				return ErrInvalidState
			}
		}
		for name, v := range s.Modifiers {
			if name == "" || !validProductionPercent(v) {
				return ErrInvalidState
			}
		}
		for id, v := range s.Efficiency {
			if !validProductionPercent(v) || !slices.ContainsFunc(i.gameplay[user].Roster(), func(c character.Instance) bool { return c.ID == id && c.Template.Profession == character.Production }) {
				return ErrInvalidState
			}
		}
		if !s.Last.IsZero() && s.Cycle.Start.IsZero() {
			// Pre-continuity saves cannot prove the in-flight cycle was uninterrupted.
			s.Work = production.Ledger{}
			s.Cycle = production.Cycle{Start: s.Last}
			i.private.Production[user] = s
		}
		if s.Cycle.Start.After(s.Last) || s.Last.IsZero() && len(s.Cycle.Sites) > 0 {
			return ErrInvalidState
		}
		for n, active := range s.Cycle.Sites {
			if n < 0 || n >= len(i.board.Tiles) || active && !i.siteWorking(user, n) {
				return ErrInvalidState
			}
		}
		for n, id := range s.Work.Cells() {
			if !s.Cycle.Sites[n] {
				return ErrInvalidState
			}
			if n < 0 || n >= len(i.board.Tiles) {
				return ErrInvalidState
			}
			if r, _, _ := resourceAt(i.board.Tiles[n], s.Rates); r != id {
				return ErrInvalidState
			}
		}
		if s.Last.IsZero() {
			if len(s.Work.Cells()) > 0 || i.hasSite(user) {
				return ErrInvalidState
			}
			continue
		}
		id := productionPrefix + user
		t, ok := i.tasks.Get(id)
		if !ok || t.Type != "production" || t.OwnerID != user || t.OwnerType != scheduler.Player || !t.Recurring || t.Paused || t.Interval != s.Interval || t.Cycle != s.Interval || !t.Due.After(s.Last) || t.Due.Sub(s.Last) > s.Interval {
			return ErrInvalidState
		}
		expected[id] = true
	}
	for _, w := range i.private.Events.Sites {
		if i.gameplay[w.OwnerID].Status() == player.Active && i.private.Production[w.OwnerID].Last.IsZero() {
			return ErrInvalidState
		}
	}
	return nil
}

func (i *GameInstance) beginSite(user string, n int, at time.Time) {
	s := i.private.Production[user]
	s.Cycle.Begin(n, at)
	i.private.Production[user] = s
}
func (i *GameInstance) interruptProduction(user string, n int) {
	s := i.private.Production[user]
	s.Cycle.Interrupt(n)
	s.Work = s.Work.Clone()
	s.Work.Discard(n)
	i.private.Production[user] = s
}

func (i *GameInstance) siteWorking(user string, n int) bool {
	w, ok := i.private.Events.Sites[n]
	return ok && i.private.Controls[n].Battle == "" && w.OwnerID == user && i.knowledge[user].Fog.CanUse(i.board, i.position(n))
}
