package instance

import (
	"game/internal/character"
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/traversal"
	"maps"
	"math"
	"slices"
	"time"
)

type personalMap struct {
	Revision uint64
	Fog      *fog.Fog
}

type savedMap struct {
	Revision  uint64
	Knowledge fog.Snapshot
}

type mapRecord struct {
	Players     map[string]savedMap
	Permissions traversal.Permissions
	Mines       map[int]tile.Deposit `json:",omitempty"`
}

func (i *GameInstance) saveMaps() *mapRecord {
	record := &mapRecord{Players: make(map[string]savedMap, len(i.knowledge)), Permissions: i.board.Permissions, Mines: i.mineChanges}
	for user, p := range i.knowledge {
		record.Players[user] = savedMap{p.Revision, p.Fog.Snapshot()}
	}
	return record
}

func (i *GameInstance) restoreMaps(record *mapRecord) error {
	if record != nil {
		if len(record.Players) != len(i.players) || !record.Permissions.Valid() {
			return fog.ErrInvalid
		}
		for user := range record.Permissions.RiverCrossing {
			if _, ok := i.players[user]; !ok {
				return fog.ErrInvalid
			}
		}
		i.board.Permissions = record.Permissions
		for index, deposit := range record.Mines {
			if index < 0 || index >= len(i.board.Tiles) || !canDeplete(i.board.Tiles[index].Mine, deposit) {
				return fog.ErrInvalid
			}
			i.board.Tiles[index].Mine = deposit
		}
		i.mineChanges = record.Mines
	}
	for user, slot := range i.worldRecord.Slots {
		base := i.board.Bases[slot]
		var p personalMap
		var err error
		if record == nil { // Legacy checkpoint: start with the base and its crop.
			p.Revision = 1
			p.Fog, err = fog.New(i.board, user, base)
		} else {
			saved := record.Players[user]
			if saved.Revision == 0 {
				return fog.ErrInvalid
			}
			p.Revision = saved.Revision
			p.Fog, err = fog.Restore(i.board, user, base, saved.Knowledge)
		}
		if err != nil {
			return err
		}
		i.knowledge[user] = p
	}
	return nil
}

// These commands are only for trusted gameplay code. Player requests must
// never grant themselves intel or bypass the exploration timer.
func (i *GameInstance) DiscoverTile(user string, p tile.Position) error {
	return i.DiscoverRegion(user, []tile.Position{p})
}
func (i *GameInstance) DiscoverRegion(user string, ps []tile.Position) error {
	return i.editKnowledge(user, nil, nil, func(f *fog.Fog) error {
		for _, p := range ps {
			if err := f.Discover(i.board, p); err != nil {
				return err
			}
		}
		return nil
	})
}
func (i *GameInstance) ScoutTile(user string, p tile.Position) error {
	return i.editKnowledge(user, &p, nil, func(f *fog.Fog) error { return f.Scout(i.board, p) })
}
func (i *GameInstance) ConcealRegion(user string, ps []tile.Position) error {
	return i.editKnowledge(user, nil, ps, func(f *fog.Fog) error { return f.HideRegion(i.board, ps) })
}

func (i *GameInstance) editKnowledge(user string, scouted *tile.Position, hidden []tile.Position, edit func(*fog.Fog) error) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.knowledge[user]; !ok || !i.acceptsInput() {
		return ErrInvalidState
	}
	return i.transact(user, time.Now(), func(now time.Time) error {
		prev := i.knowledge[user]
		if prev.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		next := prev.Fog.Clone()
		if err := edit(next); err != nil {
			return err
		}
		if slices.Equal(prev.Fog.Tiles(i.board), next.Tiles(i.board)) {
			return nil
		}
		i.knowledge[user] = personalMap{prev.Revision + 1, next}
		if _, active := i.private.Exploration[user]; active {
			if scouted != nil {
				if err := i.claim(user, *scouted); err != nil {
					return err
				}
				if err := i.setProducer(user, *scouted, character.Working); err != nil {
					return err
				}
				if err := i.scoutWater(user, *scouted, now); err != nil {
					return err
				}
			} else if err := i.resetWorkers(user, prev.Fog, next, hidden, now); err != nil {
				return err
			}
		}
		return i.syncExploration(user, now)
	})
}

func (i *GameInstance) CanUseTile(user string, p tile.Position) bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	known, ok := i.knowledge[user]
	return ok && known.Fog.CanUse(i.board, p)
}

// The frontier is server-only. Removing a source changes future expansion,
// never the tiles that have already been scouted.
func (i *GameInstance) ExplorationFrontier(user string) []tile.Position {
	i.mu.Lock()
	defer i.mu.Unlock()
	if known, ok := i.knowledge[user]; ok {
		return known.Fog.Frontier(i.board)
	}
	return nil
}

func (i *GameInstance) SetRiverCrossing(user, source string, enabled bool) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.knowledge[user]; !ok || !i.acceptsInput() {
		return ErrInvalidState
	}
	next := i.board.Permissions.Clone()
	edit := next.RevokeRiverCrossing
	if enabled {
		edit = next.GrantRiverCrossing
	}
	if !edit(user, source) {
		return ErrInvalidState
	}
	old := i.board.Permissions
	err := i.transact(user, time.Now(), func(now time.Time) error {
		i.board.Permissions = next
		return i.syncExploration(user, now)
	})
	if err != nil {
		i.board.Permissions = old
	}
	return err
}

func canDeplete(old, next tile.Deposit) bool {
	return old != (tile.Deposit{}) && next.OriginOre >= 0 && next.CrystalOre >= 0 && next.OriginOre <= old.OriginOre && next.CrystalOre <= old.CrystalOre
}

// SetMineRemaining updates the shared board, but only current scouts learn
// the new balance. An intelligence report is frozen until actual scouting.
func (i *GameInstance) SetMineRemaining(p tile.Position, next tile.Deposit) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	t, ok := i.board.At(p)
	if !ok || !i.acceptsInput() || !canDeplete(t.Mine, next) {
		return ErrInvalidState
	}
	if next == t.Mine {
		return nil
	}
	revised := maps.Clone(i.knowledge)
	for user, known := range revised {
		if known.Fog.Knowledge(p) != fog.Scouted {
			continue
		}
		if known.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		known.Revision++
		revised[user] = known
	}
	index := p.Y*i.board.Config.Width + p.X
	prev := i.knowledge
	i.knowledge = revised
	old, exists := i.mineChanges[index]
	if i.mineChanges == nil {
		i.mineChanges = map[int]tile.Deposit{}
	}
	i.mineChanges[index] = next
	i.board.Tiles[index].Mine = next
	if err := i.persistLocked(); err != nil {
		i.knowledge = prev
		i.board.Tiles[index].Mine = t.Mine
		if exists {
			i.mineChanges[index] = old
		} else {
			delete(i.mineChanges, index)
		}
		return err
	}
	i.notifyLocked()
	return nil
}
