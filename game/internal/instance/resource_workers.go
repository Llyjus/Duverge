package instance

import (
	"game/internal/character"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/tile"
	"time"
)

// These trusted hooks share one atomic edit path. A rejected transfer leaves
// both the previous assignment and its unrounded production intact.
func (i *GameInstance) AssignProducer(user, id string, p tile.Position) error {
	if id == "" {
		return ErrInvalidState
	}
	return i.editSite(user, id, nil, &p)
}
func (i *GameInstance) RecallProducer(user string, p tile.Position) error {
	return i.editSite(user, "", &p, nil)
}
func (i *GameInstance) TransferProducer(user string, from, to tile.Position) error {
	if from == to {
		return ErrInvalidState
	}
	return i.editSite(user, "", &from, &to)
}

func (i *GameInstance) editSite(user, id string, from, to *tile.Position) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.acceptsInput() || i.gameplay[user].Status() != player.Active {
		return ErrInvalidState
	}
	old := map[int]tile.Worker{}
	err := i.transact(user, time.Now(), func(now time.Time) error {
		if err := i.accrue(user, now); err != nil {
			return err
		}
		state := i.gameplay[user]
		sites := i.private.Events.Sites
		if sites == nil {
			sites = map[int]tile.Worker{}
			i.private.Events.Sites = sites
		}
		for _, p := range []*tile.Position{from, to} {
			if p == nil {
				continue
			}
			t, ok := i.board.At(*p)
			if !ok || t.Terrain == tile.Water || !i.knowledge[user].Fog.CanUse(i.board, *p) {
				return ErrInvalidState
			}
			old[i.cell(*p)] = t.Occupant
		}
		if from != nil {
			n := i.cell(*from)
			w, ok := sites[n]
			if !ok || w.OwnerID != user {
				return ErrInvalidState
			}
			id = w.CharacterID
			if err := i.board.Recall(*from, id); err != nil {
				return err
			}
			if err := state.SetStatus(id, character.Idle); err != nil {
				return err
			}
			delete(sites, n)
		}
		if to != nil {
			var worker character.Instance
			for _, c := range state.Roster() {
				if c.ID == id {
					worker = c
					break
				}
			}
			if err := i.board.Assign(*to, worker); err != nil {
				return err
			}
			if err := state.SetStatus(id, character.Working); err != nil {
				return err
			}
			n := i.cell(*to)
			sites[n] = i.board.Tiles[n].Occupant
			if err := i.startProduction(user, now); err != nil {
				return err
			}
		}
		i.gameplay[user] = state
		return nil
	})
	if err != nil {
		for n, w := range old {
			i.board.Tiles[n].Occupant = w
		}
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
func (i *GameInstance) setProducer(user string, p tile.Position, status character.Status, at time.Time) error {
	w, ok := i.private.Events.Sites[i.cell(p)]
	if !ok || w.OwnerID != user {
		return nil
	}
	if err := i.accrue(user, at); err != nil {
		return err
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
		if err := i.setProducer(user, p, character.Trapped, at); err != nil {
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
		if !t.InfiniteCrop && t.Mine == (tile.Deposit{}) {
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
