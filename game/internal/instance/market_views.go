package instance

import (
	"encoding/json"
	"game/internal/eventqueue"
	"game/internal/trade"
	"slices"
)

type offerView struct {
	ID       string          `json:"id"`
	Kind     eventqueue.Kind `json:"kind"`
	Owner    string          `json:"owner,omitempty"`
	Target   string          `json:"target,omitempty"`
	Mine     bool            `json:"mine"`
	Give     trade.Bundle    `json:"give"`
	Want     trade.Bundle    `json:"want"`
	Price    int64           `json:"price,omitempty"`
	Leading  bool            `json:"leading"`
	Deadline int64           `json:"deadline_unix_ms,omitempty"`
}

func (i *GameInstance) offerViews(user string) []offerView {
	m := i.private.Market
	views := []offerView{}
	for _, e := range m.Queue.Events {
		if !slices.Contains(e.Participants, user) {
			continue
		}
		o := m.Offers[e.ID]
		v := offerView{ID: e.ID, Kind: e.Kind, Give: o.Give, Want: o.Want, Mine: e.Owner == user}
		if e.Kind == eventqueue.Directed {
			v.Owner, v.Target = e.Owner, o.Target
		} else {
			v.Price = o.Price
			v.Leading = o.Bidder == user
		}
		if v.Mine {
			v.Give.Military = slices.Clone(o.Give.Military)
		} else {
			v.Give.Count = len(o.Give.Military)
			v.Give.Military = nil
		}
		if !e.Deadline.IsZero() {
			v.Deadline = e.Deadline.UnixMilli()
		}
		views = append(views, v)
	}
	return views
}

type marketFingerprint struct {
	session uint64
	body    string
}

func (i *GameInstance) publishMarket(d *dispatch, user string, sent map[[2]string]marketFingerprint) {
	i.mu.RLock()
	session, ok := d.ready[user]
	gateway, rev := i.players[user].Gateway, i.private.Revision
	offers := i.offerViews(user)
	results := i.private.Market.History[user] // append-only snapshots
	i.mu.RUnlock()
	if !ok {
		return
	}
	emit := func(topic, field string, rows any, empty bool) {
		key := [2]string{user, topic}
		old, exists := sent[key]
		if empty && (!exists || old.session != session) {
			return
		}
		data, err := json.Marshal(rows)
		fp := marketFingerprint{session, string(data)}
		if err != nil || old == fp {
			return
		}
		raw, err := json.Marshal(map[string]any{"viewer_id": user, "revision": rev, field: json.RawMessage(data)})
		i.mu.RLock()
		valid := i.acceptsInput() && d.ready[user] == session && i.private.Revision == rev
		i.mu.RUnlock()
		if valid && err == nil {
			d.send(Delivery{gateway, i.id, user, topic, raw})
			sent[key] = fp
		}
	}
	emit("tradeUpdate", "offers", offers, len(offers) == 0)
	if len(results) > 0 {
		emit("tradeResult", "results", results, false)
	}
}
