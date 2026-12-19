package instance

import (
	"game/internal/fog"
	"game/internal/loadout"
	"game/internal/player"
	"game/internal/team"
	"game/internal/tile"
)

func (i *GameInstance) MatchesLineup(mode string, users []string) bool {
	l, err := team.New(mode, users)
	i.mu.RLock()
	defer i.mu.RUnlock()
	return err == nil && i.private.Lineup == l
}

// Reserve all four seats, bases and personal clocks before publishing the
// instance. A late socket binds a route without reinitializing the player.
func (i *GameInstance) seedLineup(l team.Lineup) error {
	if l.Mode == "" {
		return nil
	}
	if i.roomID == "" {
		return ErrInvalidState
	}
	i.private.Lineup = l
	for _, u := range l.Users {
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
	if l.Mode != "" {
		if len(i.players) != 4 {
			return ErrInvalidState
		}
		for j, u := range l.Users {
			if slot, ok := i.worldRecord.Slots[u]; !ok || slot != j {
				return ErrInvalidState
			}
		}
	}
	return nil
}

func (i *GameInstance) ally(u string) string {
	l := i.private.Lineup
	if v := l.Partner(u); v != "" && i.private.Linked[l.Team(u)-1] {
		return v
	}
	return ""
}
func (i *GameInstance) checkContacts() {
	l := i.private.Lineup
	if l.Mode != "duo" {
		return
	}
	for j, u := range l.Users {
		v := l.Partner(u)
		if i.private.Linked[j/2] || i.gameplay[u].Status() != player.Active || i.gameplay[v].Status() != player.Active {
			continue
		}
		f := i.knowledge[u].Fog
		if f.Knowledge(i.board.Bases[j^1]) == fog.Scouted {
			i.private.Linked[j/2] = true
			continue
		}
		for n, w := range i.private.Events.Sites {
			if w.OwnerID == v && i.siteWorking(v, n) && f.Knowledge(i.position(n)) == fog.Scouted {
				i.private.Linked[j/2] = true
				break
			}
		}
	}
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
