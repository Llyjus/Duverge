package instance

import (
	"game/internal/character"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/tile"
	"time"
)

type siteAction uint8

const (
	siteAssign siteAction = iota
	siteContest
	siteRecall
	siteTransfer
	siteReplace
	siteSwap
)

type siteEdit struct {
	sequence uint64
	revision uint64
	kind     siteAction
	id       string
	from, to tile.Position
}

func (i *GameInstance) AssignProducer(user, id string, p tile.Position) error {
	return i.editSite(user, siteEdit{kind: siteAssign, id: id, to: p})
}
func (i *GameInstance) RecallProducer(user string, p tile.Position) error {
	return i.editSite(user, siteEdit{kind: siteRecall, from: p})
}
func (i *GameInstance) TransferProducer(user string, from, to tile.Position) error {
	return i.editSite(user, siteEdit{kind: siteTransfer, from: from, to: to})
}
func (i *GameInstance) ReplaceProducer(user, id string, p tile.Position) error {
	return i.editSite(user, siteEdit{kind: siteReplace, id: id, to: p})
}
func (i *GameInstance) SwapProducers(user string, a, b tile.Position) error {
	return i.editSite(user, siteEdit{kind: siteSwap, from: a, to: b})
}

func (i *GameInstance) editSite(user string, edit siteEdit) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.editSiteLocked(user, edit)
}

// Caller holds i.mu. Only the final staffing change affects continuity.
func (i *GameInstance) editSiteLocked(user string, edit siteEdit) error {
	if !i.acceptsInput() || i.gameplay[user].Status() != player.Active {
		return ErrInvalidState
	}
	from, to, id := edit.from, edit.to, edit.id
	switch edit.kind {
	case siteAssign, siteReplace, siteContest:
		if id == "" {
			return ErrInvalidState
		}
	case siteTransfer, siteSwap:
		if from == to {
			return ErrInvalidState
		}
	case siteRecall:
	default:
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
		check := func(p tile.Position) bool {
			t, ok := i.board.At(p)
			if !ok || t.Terrain == tile.Water || !i.knowledge[user].Fog.CanUse(i.board, p) {
				return false
			}
			c := i.private.Controls[i.cell(p)]
			if c.Battle != "" || now.Before(c.Until) && c.ProtectedBy != user {
				return false
			}
			old[i.cell(p)] = t.Occupant
			return true
		}
		if edit.kind != siteRecall && !check(to) {
			return ErrInvalidState
		}
		if edit.kind == siteRecall || edit.kind == siteTransfer || edit.kind == siteSwap {
			if !check(from) {
				return ErrInvalidState
			}
		}
		if edit.sequence != 0 {
			route := i.players[user]
			route.Sequence = edit.sequence
			i.players[user] = route
			i.revision++
		}
		if edit.kind == siteAssign || edit.kind == siteContest {
			n := i.cell(to)
			if edit.kind == siteContest || sites[n].OwnerID != "" {
				return i.openContest(n, user, id, edit.revision, edit.kind == siteAssign, now)
			}
			if edit.revision != 0 && edit.revision != max(1, i.private.Controls[n].Revision) {
				return ErrInvalidState
			}
		}
		recall := func(p tile.Position) (string, error) {
			n := i.cell(p)
			w, ok := sites[n]
			if !ok || w.OwnerID != user {
				return "", ErrInvalidState
			}
			if err := i.board.Recall(p, w.CharacterID); err != nil {
				return "", err
			}
			if err := state.SetStatus(w.CharacterID, character.Idle); err != nil {
				return "", err
			}
			delete(sites, n)
			return w.CharacterID, nil
		}
		assign := func(p tile.Position, workerID string) error {
			if i.reservedProducer(workerID) {
				return ErrInvalidState
			}
			for _, c := range state.Roster() {
				if c.ID != workerID {
					continue
				}
				if err := i.board.Assign(p, c); err != nil {
					return err
				}
				if err := state.SetStatus(workerID, character.Working); err != nil {
					return err
				}
				n := i.cell(p)
				sites[n] = i.board.Tiles[n].Occupant
				return nil
			}
			return ErrInvalidState
		}
		switch edit.kind {
		case siteReplace:
			prev, err := recall(to)
			if err != nil {
				return err
			}
			if prev == id {
				return ErrInvalidState
			}
		case siteSwap:
			a, err := recall(from)
			if err != nil {
				return err
			}
			b, err := recall(to)
			if err != nil {
				return err
			}
			if err := assign(from, b); err != nil {
				return err
			}
			id = a
		case siteRecall, siteTransfer:
			prev, err := recall(from)
			if err != nil {
				return err
			}
			i.interruptProduction(user, i.cell(from))
			id = prev
		}
		if edit.kind != siteRecall {
			if err := assign(to, id); err != nil {
				return err
			}
		}
		i.gameplay[user] = state
		if edit.kind == siteAssign || edit.kind == siteTransfer {
			if err := i.startProduction(user, now); err != nil {
				return err
			}
			i.beginSite(user, i.cell(to), now)
		}
		for n, prior := range old {
			if (prior.CharacterID == "") != (sites[n].CharacterID == "") {
				if err := i.staffingChange(n, now, edit.kind == siteAssign && edit.revision != 0); err != nil {
					return err
				}
			}
		}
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
	if i.reservedProducer(id) || id == i.private.Life[user].WorkerID {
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
	if status == character.Trapped {
		i.interruptProduction(user, i.cell(p))
	}
	i.gameplay[user] = state
	return nil
}
func (i *GameInstance) resetWorkers(user string, prev, next *fog.Fog, region []tile.Position, at time.Time) error {
	for _, p := range region {
		if prev.Knowledge(p) != fog.Scouted || next.Knowledge(p) == fog.Scouted {
			continue
		}
		n := i.cell(p)
		if c := i.private.Controls[n]; c.Battle != "" && (c.Challenger == user || i.private.Events.Sites[n].OwnerID == user) {
			if err := i.cancelSite(n); err != nil {
				return err
			}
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
