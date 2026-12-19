package instance

import (
	"encoding/json"
	"slices"
)

// Stored with the private checkpoint. Public snapshots expose seat numbers only.
type draftState struct {
	Version int
	Routes  [MaxPlayers]string
}

func (i *GameInstance) validDraft() bool {
	d, l := i.private.Draft, i.private.Lineup
	return d.Version == 1 && l.Mode != "" && l.Valid() && i.revision > 0 && len(i.players) == 0 && len(i.private.Eliminations) == 0 && i.deadline.IsZero()
}

func (i *GameInstance) draftSnapshot(seat int) Update {
	l := i.private.Lineup
	raw, _ := json.Marshal(map[string]any{
		"type": "draftState", "phase": "heroes", "revision": i.revision,
		"map_theme": i.board.Theme, "map_theme_zh": i.board.Theme.Chinese(),
		"seats": l.Len(), "seat": seat, "turn": 0, "mode": l.Mode,
	})
	return Update{Revision: i.revision, State: raw}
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
