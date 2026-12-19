package instance

import (
	"bytes"
	"encoding/json"
	"game/internal/character"
	"io"
	"slices"
)

// Stored with the private checkpoint. Public snapshots expose seat numbers only.
type draftState struct {
	Version   int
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
	state := map[string]any{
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
	if seat != d.Turn {
		return Update{}, ErrInvalidState
	}
	switch action {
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
	i.private.Draft = &next
	i.revision++
	if err := i.persistLocked(); err != nil {
		i.private.Draft = d
		i.revision--
		return Update{}, err
	}
	return i.draftSnapshot(-1), nil
}
