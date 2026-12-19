package instance

import (
	"crypto/sha256"
	"encoding/json"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/production"
	"game/internal/visibility"
	"strings"
	"time"
)

type productionKey struct {
	session uint64
	sum     [32]byte
}

func (s productionState) percent(n int, id string) int64 {
	mods := s.factors(n, id)
	if len(mods) == 0 {
		return 100
	}
	var l production.Ledger
	if l.Add(0, economy.Food, 100, 1, 1, mods...) != nil {
		return 0
	}
	m, _ := l.Settle(nil)
	return m[0]
}

func (i *GameInstance) workerFields(viewer, target string, mask visibility.Mask, out map[string]any) {
	if mask&(visibility.WorkerAssignments|visibility.WorkerEfficiency) == 0 {
		return
	}
	own := viewer == target
	s := i.productionFor(target)
	water := i.private.Life[target].State
	f := i.knowledge[viewer].Fog
	byID := map[string]int{}
	for n, w := range i.private.Events.Sites {
		if w.OwnerID == target {
			byID[w.CharacterID] = n
		}
	}
	if own {
		for n, c := range i.private.Controls {
			if c.Challenger == target {
				byID[c.Worker] = n
			}
		}
	}
	workers := []map[string]any{}
	for _, c := range i.gameplay[target].Roster() {
		if c.Template.Profession != character.Production {
			continue
		}
		n, assigned := byID[c.ID]
		if !assigned {
			n = -1
		}
		pump := water.WorkerID == c.ID
		row := map[string]any{}
		if mask&visibility.WorkerAssignments != 0 {
			if !own && !assigned && !pump {
				continue
			}
			if assigned || pump {
				p := water.Source
				resource := "water"
				if assigned {
					p = i.position(n)
					id, _, _ := resourceAt(i.board.Tiles[n], s.Rates)
					resource = [...]string{"", "food", "origin_ore", "crystal_ore"}[id]
				}
				if !own && f.Knowledge(p) != fog.Scouted {
					continue
				}
				r, ok := f.Relative(p)
				if !ok {
					continue
				}
				row["x"], row["y"], row["resource"] = r.X, r.Y, resource
			}
			row["character_id"] = strings.TrimPrefix(c.ID, target+":")
			row["status"] = c.Status
			if assigned && i.private.Controls[n].Battle != "" {
				row["status"] = "contested"
			}
			row["permanent"] = pump
			if own {
				row["eligible"] = assigned && s.Cycle.Sites[n] && c.Status == character.Working
			}
		}
		if mask&visibility.WorkerEfficiency != 0 {
			row["efficiency"] = s.percent(n, c.ID)
		}
		workers = append(workers, row)
	}
	if own {
		out["workers"] = workers
	} else if mask&visibility.WorkerAssignments != 0 {
		out["worker_assignments"] = workers
	} else {
		out["worker_efficiency"] = workers
	}
}

func (i *GameInstance) productionClock(id string, interval time.Duration) map[string]any {
	t, ok := i.tasks.Get(id)
	v := map[string]any{"interval_ms": interval.Milliseconds(), "paused": !ok || t.Paused}
	if ok && !t.Paused {
		v["due_unix_ms"] = t.Due.UnixMilli()
	}
	return v
}

func (i *GameInstance) publishProduction(d *dispatch, user string, sent map[string]productionKey) {
	i.mu.RLock()
	session, ok := d.ready[user]
	if !ok || !i.acceptsInput() {
		i.mu.RUnlock()
		return
	}
	rev, gateway := i.private.Revision, i.players[user].Gateway
	v, prod, food := i.productionFields(user)
	i.mu.RUnlock()
	// Exclude the ticking countdown and unrelated private revisions from deduplication.
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	key := productionKey{session, sha256.Sum256(raw)}
	if sent[user] == key {
		return
	}
	now := time.Now().UnixMilli()
	remainingTimes(prod, food, now)
	v["revision"] = rev
	body, err := json.Marshal(v)
	if err != nil {
		return
	}
	i.mu.RLock()
	valid := d.ready[user] == session && i.private.Revision == rev && i.acceptsInput()
	i.mu.RUnlock()
	if valid {
		d.send(Delivery{gateway, i.id, user, "productionUpdate", body})
		sent[user] = key
	}
}

func (i *GameInstance) productionFields(user string) (map[string]any, map[string]any, map[string]any) {
	prod := i.productionClock(productionPrefix+user, i.productionFor(user).Interval)
	food := i.productionClock(consumptionPrefix+user, i.private.Consumption[user].Interval)
	v := map[string]any{"viewer_id": user, "production": prod, "consumption": food}
	i.foodFields(user, visibility.All, v)
	i.workerFields(user, user, visibility.All, v)
	return v, prod, food
}
func remainingTimes(prod, food map[string]any, now int64) {
	for _, clock := range []map[string]any{prod, food} {
		due, _ := clock["due_unix_ms"].(int64)
		clock["remaining_ms"] = max(0, due-now)
	}
}
