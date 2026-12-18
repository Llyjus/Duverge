package instance

import (
	"game/internal/character"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/tile"
	"time"
)

// Trusted production hooks. Sites, unlike permanent water bindings, may
// release their worker once the owner has regained access.
func (i *GameInstance) AssignProducer(user, id string, p tile.Position) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.acceptsInput() || i.gameplay[user].Status() != player.Active {
		return ErrInvalidState
	}
	t, ok := i.board.At(p)
	if !ok || t.Terrain == tile.Water {
		return ErrInvalidState
	}
	n := i.cell(p)
	err := i.transact(user, time.Now(), func(time.Time) error {
		if !i.knowledge[user].Fog.CanUse(i.board, p) {
			return ErrInvalidState
		}
		state := i.gameplay[user]
		for _, c := range state.Roster() {
			if c.ID != id {
				continue
			}
			if err := i.board.Assign(p, c); err != nil {
				return err
			}
			if err := state.SetStatus(id, character.Working); err != nil {
				return err
			}
			if i.private.Events.Sites == nil {
				i.private.Events.Sites = map[int]tile.Worker{}
			}
			i.private.Events.Sites[n] = i.board.Tiles[n].Occupant
			i.gameplay[user] = state
			return nil
		}
		return ErrInvalidState
	})
	if err != nil {
		i.board.Tiles[n].Occupant = t.Occupant
	}
	return err
}
func (i *GameInstance) RecallProducer(user string, p tile.Position) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	t, ok := i.board.At(p)
	if !ok || !i.acceptsInput() || i.gameplay[user].Status() != player.Active {
		return ErrInvalidState
	}
	n := i.cell(p)
	err := i.transact(user, time.Now(), func(time.Time) error {
		w, ok := i.private.Events.Sites[n]
		if !ok || w.OwnerID != user || !i.knowledge[user].Fog.CanUse(i.board, p) {
			return ErrInvalidState
		}
		if err := i.board.Recall(p, w.CharacterID); err != nil {
			return err
		}
		state := i.gameplay[user]
		if err := state.SetStatus(w.CharacterID, character.Idle); err != nil {
			return err
		}
		delete(i.private.Events.Sites, n)
		i.gameplay[user] = state
		return nil
	})
	if err != nil {
		i.board.Tiles[n].Occupant = t.Occupant
	}
	return err
}
func (i *GameInstance) boundWorker(user, id string) bool {
	if id == i.private.Life[user].WorkerID {
		return true
	}
	for _, w := range i.private.Events.Sites {
		if w.CharacterID == id {
			return true
		}
	}
	return false
}
func (i *GameInstance) setProducer(user string, p tile.Position, status character.Status) error {
	w, ok := i.private.Events.Sites[i.cell(p)]
	if !ok || w.OwnerID != user {
		return nil
	}
	state := i.gameplay[user]
	if err := state.SetStatus(w.CharacterID, status); err != nil {
		return err
	}
	i.gameplay[user] = state
	return nil
}
func (i *GameInstance) resetWorkers(user string, prev, next *fog.Fog, region []tile.Position, at time.Time) error {
	for _, p := range region {
		if prev.Knowledge(p) != fog.Scouted || next.Knowledge(p) == fog.Scouted {
			continue
		}
		if err := i.setProducer(user, p, character.Trapped); err != nil {
			return err
		}
		l := i.private.Life[user]
		if l.Hide(p, at) {
			if err := i.changeLife(user, l, at); err != nil {
				return err
			}
		}
	}
	return nil
}
func (i *GameInstance) restoreSites() error {
	seen := map[string]bool{}
	for n, w := range i.private.Events.Sites {
		if n < 0 || n >= len(i.board.Tiles) || seen[w.CharacterID] || w.CharacterID == "" || w.WaterBound || w.Profession != character.Production || w.CharacterID == i.private.Life[w.OwnerID].WorkerID {
			return ErrInvalidState
		}
		t := &i.board.Tiles[n]
		if _, mined := i.mineChanges[n]; !mined && !t.InfiniteCrop && t.Mine == (tile.Deposit{}) {
			return ErrInvalidState
		}
		for _, c := range i.gameplay[w.OwnerID].Roster() {
			if c.ID != w.CharacterID {
				continue
			}
			want := character.Working
			if i.knowledge[w.OwnerID].Fog.Knowledge(i.position(n)) != fog.Scouted {
				want = character.Trapped
			}
			if c.Template.Profession != character.Production || c.Status != want {
				return ErrInvalidState
			}
			seen[c.ID] = true
			t.Occupant = w
		}
		if !seen[w.CharacterID] {
			return ErrInvalidState
		}
	}
	return nil
}
