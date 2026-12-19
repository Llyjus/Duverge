package instance

import (
	"game/internal/character"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/tile"
	"math"
	"time"
)

func (i *GameInstance) restoreControls(expected map[string]bool) error {
	if i.private.CollisionWindow < 0 {
		return ErrInvalidState
	}
	seen := map[string]bool{}
	fights := map[string]bool{}
	var next time.Time
	for n, c := range i.private.Controls {
		if n < 0 || n >= len(i.board.Tiles) || c.Revision < 2 || c.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		t := i.board.Tiles[n]
		if !t.InfiniteCrop && t.Mine == (tile.Deposit{}) {
			return ErrInvalidState
		}
		w := i.private.Events.Sites[n]
		if (c.ProtectedBy == "") != c.Until.IsZero() || (c.Worker == "") != (c.Battle == "") || (c.Challenger == "") != (c.Battle == "") {
			return ErrInvalidState
		}
		if !c.AssignedAt.IsZero() || c.Candidates != nil {
			if c.AssignedAt.IsZero() || w.OwnerID == "" || c.Battle != "" || c.ProtectedBy != "" {
				return ErrInvalidState
			}
			for u, ok := range c.Candidates {
				if _, exists := i.players[u]; !exists || !ok || u == w.OwnerID {
					return ErrInvalidState
				}
			}
		}
		if c.ProtectedBy != "" {
			if c.Battle != "" || i.gameplay[c.ProtectedBy].Status() != player.Active || w.OwnerID != "" && w.OwnerID != c.ProtectedBy {
				return ErrInvalidState
			}
			if next.IsZero() || c.Until.Before(next) {
				next = c.Until
			}
		}
		if c.Battle == "" {
			continue
		}
		m, ok := i.private.Battles.Active[c.Battle]
		if !ok || m.Kind != "contest" || m.Sides[0].User != c.Challenger || m.Sides[1].User != w.OwnerID || fights[c.Battle] || seen[c.Worker] {
			return ErrInvalidState
		}
		for _, u := range []string{c.Challenger, w.OwnerID} {
			if !i.knowledge[u].Fog.CanUse(i.board, i.position(n)) {
				return ErrInvalidState
			}
		}
		for _, ch := range i.gameplay[c.Challenger].Roster() {
			if ch.ID == c.Worker && ch.Status == character.Idle && ch.Template.Profession == character.Production {
				seen[c.Worker] = true
			}
		}
		if !seen[c.Worker] {
			return ErrInvalidState
		}
		fights[c.Battle] = true
	}
	if !next.IsZero() {
		task, ok := i.tasks.Get(protectionTask)
		if !ok || task.Type != "protection" || task.OwnerType != scheduler.Global || task.Recurring || task.Paused || !task.Due.Equal(next) {
			return ErrInvalidState
		}
		expected[protectionTask] = true
	}
	return nil
}
