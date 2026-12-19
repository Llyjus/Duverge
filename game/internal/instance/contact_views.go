package instance

import "encoding/json"

type contactView struct {
	User       string `json:"user_id"`
	Cause      string `json:"cause"`
	Discovered bool   `json:"discovered_by_me"`
	Teammate   bool   `json:"teammate"`
	*relativeCell
	At int64 `json:"at_unix_ms,omitempty"`
}

func (i *GameInstance) contactViews(viewer string) []contactView {
	var out []contactView
	for _, r := range i.private.Contacts {
		other := r.Other
		if viewer != r.Discoverer {
			if viewer != r.Other {
				continue
			}
			other = r.Discoverer
		}
		v := contactView{User: other, Cause: r.Cause, Teammate: i.private.Lineup.Partner(viewer) == other}
		if r.Cause != "legacy" {
			p, ok := i.knowledge[viewer].Fog.Relative(r.Position)
			if !ok {
				continue
			}
			v.relativeCell = &relativeCell{X: p.X, Y: p.Y}
			v.At = r.At.UnixMilli()
			v.Discovered = viewer == r.Discoverer
		}
		out = append(out, v)
	}
	return out
}

// Contacts only grow. A cumulative snapshot survives coalesced notifications
// and is replayed once per new session.
func (i *GameInstance) publishContacts(d *dispatch, user string, sent map[string][2]uint64) {
	i.mu.RLock()
	session, ok := d.ready[user]
	contacts := i.contactViews(user)
	key := [2]uint64{session, uint64(len(contacts))}
	if !ok || len(contacts) == 0 || sent[user] == key || !i.acceptsInput() {
		i.mu.RUnlock()
		return
	}
	gateway, revision := i.players[user].Gateway, i.private.Revision
	i.mu.RUnlock()
	raw, err := json.Marshal(map[string]any{"viewer_id": user, "revision": revision, "contacts": contacts})
	i.mu.RLock()
	valid := d.ready[user] == session && i.private.Revision == revision && i.acceptsInput()
	i.mu.RUnlock()
	if err == nil && valid {
		d.send(Delivery{gateway, i.id, user, "contactUpdate", raw})
		sent[user] = key
	}
}
