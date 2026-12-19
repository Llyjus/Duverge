package instance

import (
	"game/internal/character"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/tile"
	"maps"
	"math"
	"time"
)

// Record only changed tiles. One batch can debit the same mine repeatedly.
type mineBefore struct {
	cell  tile.Tile
	saved bool
}
type mineUndo map[int]mineBefore

func (u mineUndo) restore(i *GameInstance) {
	for n, b := range u {
		i.board.Tiles[n] = b.cell
		if b.saved {
			i.mineChanges[n] = b.cell.Mine
		} else {
			delete(i.mineChanges, n)
		}
	}
}

func (i *GameInstance) changeMine(n int, next tile.Deposit, undo mineUndo, at time.Time) error {
	t := &i.board.Tiles[n]
	if !canDeplete(t.Mine, next) {
		return ErrInvalidState
	}
	if next == t.Mine {
		return nil
	}
	if _, ok := undo[n]; !ok {
		_, saved := i.mineChanges[n]
		undo[n] = mineBefore{*t, saved}
	}
	empty := next == (tile.Deposit{})
	p := i.position(n)
	for user, k := range i.knowledge {
		switch k.Fog.Knowledge(p) {
		case fog.Scouted:
		case fog.Discovered:
			if !empty {
				continue
			}
			k.Fog = k.Fog.Clone()
			if err := k.Fog.Hide(i.board, p); err != nil {
				return err
			}
		default:
			continue
		}
		if k.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		k.Revision++
		i.knowledge[user] = k
	}
	if empty {
		if i.private.Controls[n].Battle != "" {
			return ErrInvalidState
		}
		delete(i.private.Controls, n)
		if err := i.scheduleProtection(at); err != nil {
			return err
		}
		if w, ok := i.private.Events.Sites[n]; ok {
			state := i.gameplay[w.OwnerID]
			if state.Status() == player.Active {
				if err := state.SetStatus(w.CharacterID, character.Idle); err != nil {
					return err
				}
				i.gameplay[w.OwnerID] = state
			}
			delete(i.private.Events.Sites, n)
		}
		*t = tile.Tile{Terrain: tile.Plains}
		for u, s := range i.private.Production {
			s.Work = s.Work.Clone()
			s.Work.Discard(n)
			if s.Cycle.Sites[n] {
				s.Cycle.Interrupt(n)
			}
			if _, ok := s.TilePercent[n]; ok {
				s.TilePercent = maps.Clone(s.TilePercent)
				delete(s.TilePercent, n)
			}
			i.private.Production[u] = s
		}
	} else {
		t.Mine = next
	}
	if i.mineChanges == nil {
		i.mineChanges = map[int]tile.Deposit{}
	}
	i.mineChanges[n] = next
	return nil
}

// SetMineRemaining uses the same visibility and release rules as production.
func (i *GameInstance) SetMineRemaining(p tile.Position, next tile.Deposit) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.acceptsInput() {
		return ErrInvalidState
	}
	if err := i.flushResources(time.Now()); err != nil {
		return err
	}
	t, ok := i.board.At(p)
	if !ok || !canDeplete(t.Mine, next) {
		return ErrInvalidState
	}
	if t.Mine == next {
		return nil
	}
	old, rosters, known := i.private.clone(), maps.Clone(i.gameplay), maps.Clone(i.knowledge)
	queue := i.tasks.Snapshot()
	undo := mineUndo{}
	err := i.changeMine(i.cell(p), next, undo, time.Now())
	if err == nil {
		err = i.commitPrivate()
	}
	if err != nil {
		undo.restore(i)
		i.tasks, _ = scheduler.Restore(queue)
		i.private, i.gameplay, i.knowledge = old, rosters, known
	}
	return err
}
