package instance

import (
	"game/internal/player"
	"game/internal/scheduler"
	"strconv"
)

func (i *GameInstance) restoreBattles(expected map[string]bool) error {
	state := i.private.Battles
	seen := map[string]bool{}
	validID := func(id string) bool {
		n, e := strconv.ParseUint(id, 10, 64)
		if e != nil || n == 0 || n > state.Serial || strconv.FormatUint(n, 10) != id || seen[id] {
			return false
		}
		seen[id] = true
		return true
	}
	for id, m := range state.Active {
		if !validID(id) || m.ID != id || !m.Valid() || m.Ready() || i.private.Lineup.Partner(m.Sides[0].User) == m.Sides[1].User {
			return ErrInvalidState
		}
		for _, s := range m.Sides {
			if i.gameplay[s.User].Status() != player.Active {
				return ErrInvalidState
			}
			if _, err := i.army(s, id); err != nil {
				return err
			}
		}
		key := battlePrefix + id
		t, ok := i.tasks.Get(key)
		if !ok || t.Type != "battle" || t.OwnerType != scheduler.Battle || t.OwnerID != id || t.Paused || t.Recurring || !t.Due.Equal(m.Due) || t.Interval != t.Cycle || t.BaseInterval != t.Interval {
			return ErrInvalidState
		}
		expected[key] = true
	}
	if len(state.Recent) > battleHistory {
		return ErrInvalidState
	}
	for _, r := range state.Recent {
		if !r.Loot.Valid() || !validID(r.ID) || r.At.IsZero() || r.Kind != "contest" && r.Kind != "siege" || r.Users[0] == r.Users[1] || winner(r.Users, r.Power) != r.Winner {
			return ErrInvalidState
		}
		for j, u := range r.Users {
			if _, ok := i.players[u]; !ok || r.Losses[j] < 0 || r.Power[j] < 0 || r.Losses[j] == 0 && r.Power[j] != 0 {
				return ErrInvalidState
			}
		}
	}
	return nil
}
