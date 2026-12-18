package instance

import (
	"encoding/json"
	"game/internal/survival"
	"strings"
	"time"
)

type survivalKey struct {
	Session uint64
	State   survival.State
	Active  bool
}

func famineView(s survival.State) map[string]any {
	reasons := []string{}
	if s.Shortages&survival.WaterShortage != 0 {
		reasons = append(reasons, "water")
	}
	if s.Shortages&survival.FoodShortage != 0 {
		reasons = append(reasons, "food")
	}
	return map[string]any{"active": s.Shortages != 0, "reasons": reasons}
}

func (i *GameInstance) survivalViewLocked(user string, session uint64, now time.Time) (map[string]any, survivalKey) {
	s := i.private.Life[user].State
	_, active := i.private.Exploration[user]
	water := map[string]any{"status": s.Name(), "permanent": s.WorkerID != "", "interrupted": s.Interrupted}
	if !active {
		water["status"] = "inactive"
	} else if !s.Deadline.IsZero() {
		water["deadline_unix_ms"] = s.Deadline.UnixMilli()
		water["remaining_ms"] = max(0, s.Deadline.Sub(now).Milliseconds())
	}
	if s.Found {
		p, _ := i.knowledge[user].Fog.Relative(s.Source)
		water["position"] = map[string]int{"x": p.X, "y": p.Y}
	}
	if s.WorkerID != "" {
		water["worker_id"] = strings.TrimPrefix(s.WorkerID, user+":")
	}
	return map[string]any{"viewer_id": user, "revision": i.private.Revision, "water": water, "famine": famineView(s), "permissions": s.Permissions()}, survivalKey{session, s, active}
}
func (i *GameInstance) publishSurvival(d *dispatch, user string, sent map[string]survivalKey) {
	i.mu.RLock()
	session, ok := d.ready[user]
	if !ok || !i.acceptsInput() {
		i.mu.RUnlock()
		return
	}
	v, key := i.survivalViewLocked(user, session, time.Now())
	revision := i.private.Revision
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
	valid := d.ready[user] == session && i.private.Revision == revision && i.acceptsInput()
	i.mu.RUnlock()
	if valid {
		d.send(Delivery{gateway, i.id, user, "survivalUpdate", body})
		sent[user] = key
	}
}
