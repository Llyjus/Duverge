package instance

import (
	"bytes"
	"encoding/json"
	"game/internal/character"
	"game/internal/loadout"
	"io"
	"slices"
)

// Stored with the private checkpoint. Public snapshots expose seat numbers only.
type draftState struct {
	Version   int
	Loadouts  [MaxPlayers][]string
	Turn      int
	Heroes    [MaxPlayers]string
	Sequences [MaxPlayers]uint64
	Routes    [MaxPlayers]string
}

func (i *GameInstance) validDraft() bool {
	d, l := i.private.Draft, i.private.Lineup
	if d.Turn < 0 || d.Turn > l.Len() {
		return false
	}
	seen := map[string]bool{}
	for j, id := range d.Heroes {
		if ids := d.Loadouts[j]; ids != nil {
			if j >= l.Len() || d.Turn != l.Len() || len(ids) != 16 || ids[0] != id {
				return false
			}
			if _, err := loadout.LockIDs(ids); err != nil {
				return false
			}
		}
		if j >= l.Len() && (d.Routes[j] != "" || d.Sequences[j] != 0) {
			return false
		}
		if id == "" {
			if j < d.Turn || d.Sequences[j] != 0 {
				return false
			}
			continue
		}
		t, ok := character.Roster().Lookup(id)
		if j >= l.Len() || j > d.Turn || !ok || !t.Hero || seen[id] || !i.board.Theme.AllowsHero(id) || d.Sequences[j] == 0 {
			return false
		}
		seen[id] = true
	}
	return d.Version == 1 && l.Mode != "" && l.Valid() && i.revision > 0 && len(i.players) == 0 && len(i.private.Eliminations) == 0 && i.deadline.IsZero()
}

func (i *GameInstance) draftSnapshot(seat int) Update {
	l := i.private.Lineup
	d := i.private.Draft
	phase := "heroes"
	if d.Turn == l.Len() {
		phase = "loadouts"
	}
	ready := make([]bool, l.Len())
	for j := range ready {
		ready[j] = d.Loadouts[j] != nil
	}
	state := map[string]any{"ready": ready,
		"type": "draftState", "phase": phase, "revision": i.revision,
		"map_theme": i.board.Theme, "map_theme_zh": i.board.Theme.Chinese(),
		"seats": l.Len(), "turn": d.Turn, "mode": l.Mode,
		"heroes": d.Heroes[:l.Len()], "sequences": d.Sequences[:l.Len()],
	}
	targets := map[string][]string{}
	if seat >= 0 {
		state["seat"] = seat
	} else {
		for j, gw := range d.Routes[:l.Len()] {
			if gw != "" {
				targets[gw] = append(targets[gw], l.Users[j])
			}
		}
	}
	raw, _ := json.Marshal(state)
	return Update{Revision: i.revision, State: raw, Targets: targets}
}

func (i *GameInstance) joinDraft(gateway, room, user string) (Update, error) {
	l := i.private.Lineup
	seat := slices.Index(l.Users[:l.Len()], user)
	if gateway == "" || room != i.roomID || seat < 0 || !i.acceptsInput() {
		return Update{}, ErrInvalidState
	}
	d := i.private.Draft
	old := d.Routes[seat]
	d.Routes[seat] = gateway
	if err := i.persistLocked(); err != nil {
		d.Routes[seat] = old
		return Update{}, err
	}
	return i.draftSnapshot(seat), nil
}

func draftPayload(raw []byte, target any) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 4096 || raw[0] != '{' {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(target) == nil && dec.Decode(new(any)) == io.EOF
}

// DraftAction serializes each seat's commands with its checkpoint. The next
// seat cannot act until the previous confirmation has been durably accepted.
func (i *GameInstance) DraftAction(gateway, user string, seq uint64, action string, data []byte) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	d, l := i.private.Draft, i.private.Lineup
	seat := slices.Index(l.Users[:l.Len()], user)
	if !i.acceptsInput() || d == nil || seat < 0 || gateway == "" || d.Routes[seat] != gateway || seq == 0 || seq != d.Sequences[seat]+1 || i.revision == ^uint64(0) {
		return Update{}, ErrInvalidState
	}
	next := *d
	if action != "submitLoadout" && seat != d.Turn {
		return Update{}, ErrInvalidState
	}
	switch action {
	case "submitLoadout":
		var in struct {
			IDs []string `json:"templateIds"`
		}
		if d.Turn != l.Len() || d.Loadouts[seat] != nil || !draftPayload(data, &in) || len(in.IDs) != 16 || in.IDs[0] != d.Heroes[seat] {
			return Update{}, ErrInvalidState
		}
		if _, err := loadout.LockIDs(in.IDs); err != nil {
			return Update{}, err
		}
		next.Loadouts[seat] = in.IDs
	case "pickHero":
		var in struct {
			Hero string `json:"hero"`
		}
		if !draftPayload(data, &in) {
			return Update{}, ErrInvalidState
		}
		hero, ok := character.Roster().Lookup(in.Hero)
		if !ok || !hero.Hero || !i.board.Theme.AllowsHero(in.Hero) || slices.Contains(d.Heroes[:seat], in.Hero) {
			return Update{}, ErrInvalidState
		}
		next.Heroes[seat] = in.Hero
	case "confirmHero":
		if !draftPayload(data, &struct{}{}) || d.Heroes[seat] == "" {
			return Update{}, ErrInvalidState
		}
		next.Turn++
	default:
		return Update{}, ErrInvalidState
	}
	next.Sequences[seat] = seq
	if action == "submitLoadout" && !slices.ContainsFunc(next.Loadouts[:l.Len()], func(ids []string) bool { return ids == nil }) {
		return i.startDraft(&next)
	}
	i.private.Draft = &next
	i.revision++
	if err := i.persistLocked(); err != nil {
		i.private.Draft = d
		i.revision--
		return Update{}, err
	}
	return i.draftSnapshot(-1), nil
}

// Stage births and timers off the live instance. Only the complete lineup
// enters the checkpoint, so a failed final submission can be safely retried.
func (i *GameInstance) startDraft(d *draftState) (Update, error) {
	world := *i.worldRecord
	world.Slots = map[string]int{}
	next, err := newWithWorld(i.id, i.roomID, &world, nil)
	if err != nil {
		return Update{}, err
	}
	defer next.cancel()
	if err = next.Start(); err != nil {
		return Update{}, err
	}
	l := i.private.Lineup
	next.clearUnusedBases(l)
	next.private = newPrivate(i.private.Rules)
	next.private.RoomType = i.private.RoomType
	next.private.Lineup = l
	next.revision = i.revision
	for j, u := range l.Users[:l.Len()] {
		preset, err := loadout.LockIDs(d.Loadouts[j])
		if err != nil {
			return Update{}, err
		}
		if _, err = next.joinLocked(d.Routes[j], i.roomID, u, preset, true); err != nil {
			return Update{}, err
		}
		p := next.players[u]
		p.Sequence = d.Sequences[j]
		next.players[u] = p
	}
	next.db, next.lease, next.saved = i.db, i.lease, i.saved
	if err = next.persistLocked(); err != nil {
		return Update{}, err
	}
	i.saved, i.revision, i.createdAt = next.saved, next.revision, next.createdAt
	i.worldRecord, i.board, i.knowledge = next.worldRecord, next.board, next.knowledge
	i.players, i.gameplay, i.private, i.tasks = next.players, next.gameplay, next.private, next.tasks
	select {
	case i.wake <- struct{}{}:
	default:
	}
	return i.snapshotPlayers(), nil
}
