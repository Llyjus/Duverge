package instance

import (
	"game/internal/fog"
	"game/internal/loadout"
	"game/internal/player"
	"game/internal/team"
	"game/internal/tile"
	"os"
)

func (i *GameInstance) RoomType() string {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.private.RoomType
}

func (i *GameInstance) MatchesLineup(mode string, users []string) bool {
	l, err := team.New(mode, users)
	i.mu.RLock()
	defer i.mu.RUnlock()
	return err == nil && i.private.Lineup == l
}

// World generation always reserves four spawn positions. Turn unused sites
// back into ordinary plains before fog is initialized or restored.
func (i *GameInstance) clearUnusedBases(l team.Lineup) {
	if l.Mode != "solo" {
		return
	}
	i.board.BaseCount = l.Len()
	for slot := l.Len(); slot < len(i.board.Bases); slot++ {
		p := i.board.Bases[slot]
		i.board.Tiles[p.Y*i.board.Config.Width+p.X].Building = ""
	}
}

// Reserve the roster's seats, bases and personal clocks before publishing the
// instance. A late socket binds a route without reinitializing the player.
func (i *GameInstance) seedLineup(l team.Lineup) error {
	if l.Mode == "" {
		return nil
	}
	if i.roomID == "" {
		return ErrInvalidState
	}
	i.clearUnusedBases(l)
	i.private.Lineup = l
	if os.Getenv("GAME_DRAFT_ENABLED") == "true" {
		i.private.Draft = &draftState{Version: 1}
		i.revision = 1
		return nil
	}
	for _, u := range l.Users[:l.Len()] {
		if _, err := i.joinLocked("", i.roomID, u, loadout.Default(), true); err != nil {
			return err
		}
	}
	return nil
}
func (i *GameInstance) validateLineup() error {
	l := i.private.Lineup
	if !l.Valid() || l.Mode != "duo" && i.private.Linked != [2]bool{} {
		return ErrInvalidState
	}
	if i.private.Draft != nil {
		if !i.validDraft() {
			return ErrInvalidState
		}
		return nil
	}
	if l.Mode != "" {
		if len(i.players) != l.Len() {
			return ErrInvalidState
		}
		eliminated := map[string]bool{}
		for _, e := range i.private.Eliminations {
			if l.Team(e.User) == 0 || l.Team(e.Killer) == 0 || l.Team(e.User) == l.Team(e.Killer) || eliminated[e.User] || eliminated[e.Killer] {
				return ErrInvalidState
			}
			eliminated[e.User] = true
		}
		for j, u := range l.Users[:l.Len()] {
			if eliminated[u] != (i.gameplay[u].Status() == player.Eliminated) {
				return ErrInvalidState
			}
			if slot, ok := i.worldRecord.Slots[u]; !ok || slot != j {
				return ErrInvalidState
			}
		}
	}
	return nil
}

func (i *GameInstance) ally(u string) string {
	l := i.private.Lineup
	if v := l.Partner(u); v != "" {
		if _, ok := i.private.Contacts.Find(u, v); ok {
			return v
		}
	}
	return ""
}
func (i *GameInstance) teamMapRevision(u string) uint64 {
	rev := i.knowledge[u].Revision
	if v := i.ally(u); v != "" {
		rev += i.knowledge[v].Revision
	}
	return rev
}

// Shared observations are a projection only. Never write into either fog,
// exploration frontier, water source or reward state.
func (i *GameInstance) teamMap(u string, known personalMap) MapView {
	view := i.mapViewLocked(u, known)
	v := i.ally(u)
	if v == "" {
		return view
	}
	view.Revision = i.teamMapRevision(u)
	if i.gameplay[v].Status() != player.Active {
		return view
	}
	other := i.knowledge[v]
	index := map[tile.Position]int{}
	for j, x := range view.Tiles {
		index[tile.Position{X: x.X, Y: x.Y}] = j
	}
	for _, x := range i.mapViewLocked(v, other).Tiles {
		if x.Knowledge != fog.Scouted {
			continue
		}
		p, _ := other.Fog.Absolute(tile.Position{X: x.X, Y: x.Y})
		if known.Fog.Knowledge(p) == fog.Scouted {
			continue
		}
		r, _ := known.Fog.Relative(p)
		x.X, x.Y, x.Shared, x.Knowledge, x.MineOwner = r.X, r.Y, true, fog.Discovered, false
		if j, ok := index[r]; ok {
			view.Tiles[j] = x
		} else {
			view.Tiles = append(view.Tiles, x)
		}
	}
	return view
}
