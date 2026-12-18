package instance

import (
	"encoding/json"
	"game/internal/exploration"
	"game/internal/tile"
	"time"
)

// Do not fingerprint the ticking remaining time. No periodic network
// traffic is needed between changes to the task, target or subscription.
type explorationKey struct {
	Session             uint64
	Population          int
	Mode                exploration.Mode
	HasTarget           bool
	Target, Destination tile.Position
	Due                 time.Time
	Interval, Remaining time.Duration
	Paused              bool
}

type ExplorationView struct {
	exploration.View
	Viewer      string `json:"viewer_id"`
	Revision    uint64 `json:"revision"`
	Population  int    `json:"population"`
	Paused      bool   `json:"paused"`
	IntervalMS  int64  `json:"interval_ms"`
	RemainingMS int64  `json:"remaining_ms"`
	DueMS       int64  `json:"due_unix_ms,omitempty"`
}

func (i *GameInstance) explorationViewLocked(user string, session uint64, now time.Time) (ExplorationView, explorationKey) {
	s, ok := i.private.Exploration[user]
	t, active := i.tasks.Get(explorationPrefix + user)
	k := explorationKey{Session: session, Population: i.explorers(user), Mode: s.Mode, Due: t.Due, Interval: t.Interval, Remaining: t.Remaining, Paused: t.Paused || !active}
	v := ExplorationView{Viewer: user, Revision: i.private.Revision, Population: k.Population, Paused: k.Paused, IntervalMS: t.Interval.Milliseconds(), RemainingMS: t.Remaining.Milliseconds()}
	if !ok {
		return v, k
	}
	if s.Target != nil {
		k.HasTarget = true
		k.Target = *s.Target
	}
	if s.Destination != nil {
		k.Destination = *s.Destination
	}
	v.View = s.View(i.knowledge[user].Fog)
	if !k.Paused {
		v.DueMS = t.Due.UnixMilli()
		v.RemainingMS = max(0, t.Due.Sub(now).Milliseconds())
	}
	return v, k
}

func (i *GameInstance) ExplorationView(user string) (ExplorationView, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if _, ok := i.players[user]; !ok {
		return ExplorationView{}, false
	}
	v, _ := i.explorationViewLocked(user, 0, time.Now())
	return v, true
}

func (i *GameInstance) publishExploration(d *dispatch, user string, sent map[string]explorationKey) {
	i.mu.RLock()
	session, ok := d.ready[user]
	if !ok || !i.acceptsInput() {
		i.mu.RUnlock()
		return
	}
	v, key := i.explorationViewLocked(user, session, time.Now())
	gateway := i.players[user].Gateway
	i.mu.RUnlock()
	if old, ok := sent[user]; ok && old == key {
		return
	}
	body, err := json.Marshal(v)
	if err != nil {
		return
	}
	i.mu.RLock()
	valid := d.ready[user] == session && i.private.Revision == v.Revision && i.acceptsInput()
	i.mu.RUnlock()
	if valid {
		d.send(Delivery{gateway, i.id, user, "explorationUpdate", body})
		sent[user] = key
	}
}
