package instance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"game/internal/player"
	"game/internal/scheduler"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

const matchPrefix = "game_match:"

// A FINISHING record is also the durable outbox. No second write is needed
// between committing the result and making it available for delivery.
type checkpoint struct {
	Gameplay             map[string]player.Snapshot `json:",omitempty"`
	Tasks                scheduler.Snapshot         `json:",omitempty"`
	Results              map[string]TaskResult      `json:",omitempty"`
	Version              int
	ID, RoomID           string
	CreatedAt, UpdatedAt time.Time
	DeadlineMS           int64
	Revision             uint64
	Players              map[string]Player
	Routes               map[string]string
	Pending              *Completion
}

// Fence stale writers and a late START after a Room rollback. Redis may
// retry a request whose response was lost, hence the equality check.
var storeMatch = redis.NewScript(`
local old = redis.call('GET',KEYS[1]) or ''
if old == ARGV[2] then return 1 end
if old ~= ARGV[1] then return 0 end
if ARGV[2] == '' then
 redis.call('DEL',KEYS[1])
 return 1
end
if ARGV[4] == 'running' then
 local room = redis.call('GET',KEYS[2])
 if not room then return 0 end
 local r = cjson.decode(room)
 if r.status ~= 'in_game' or r.gameInstanceId ~= ARGV[3] then return 0 end
end
redis.call('SET',KEYS[1],ARGV[2])
return 1`)

var errSuperseded = errors.New("match checkpoint or room ownership changed")

func (i *GameInstance) persistLocked() error {
	if i.db == nil {
		return nil
	}
	cp := checkpoint{Version: 1, ID: i.id, RoomID: i.roomID, CreatedAt: i.createdAt, UpdatedAt: i.updatedAt,
		DeadlineMS: i.deadline.UnixMilli(), Revision: i.revision, Players: i.players, Routes: map[string]string{}}
	if i.tasks != nil {
		cp.Tasks = i.tasks.Snapshot()
		cp.Results = i.results
	}
	cp.Gameplay = make(map[string]player.Snapshot, len(i.gameplay))
	for user, state := range i.gameplay {
		cp.Gameplay[user] = state.Snapshot()
	}
	for user, p := range i.players {
		cp.Routes[user] = p.Gateway
	}
	phase := "running"
	if i.state == StateFinishing {
		cp.Pending = &i.completion
		phase = "pending"
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	return i.replaceLocked(string(raw), phase)
}

func (i *GameInstance) replaceLocked(raw, phase string) error {
	if i.db == nil || i.saved == raw {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ok, err := storeMatch.Run(ctx, i.db, []string{matchPrefix + i.id, "room:" + i.roomID}, i.saved, raw, i.id, phase).Int()
	if err != nil {
		return fmt.Errorf("persist match %s: %w", i.id, err)
	}
	if ok != 1 {
		return errSuperseded
	}
	i.saved = raw
	return nil
}

// Recover runs before accepting streams. Deadlines are absolute, so downtime
// counts toward match duration. Pending events replay even after Room reset.
func (m *Manager) Recover(ctx context.Context, db *redis.Client) error {
	m.db = db
	it := db.Scan(ctx, 0, matchPrefix+"*", 128).Iterator()
	for it.Next(ctx) {
		key := it.Val()
		raw, err := db.Get(ctx, key).Result()
		if err == redis.Nil {
			continue
		}
		if err != nil {
			return err
		}
		var cp checkpoint
		if err := json.Unmarshal([]byte(raw), &cp); err != nil || cp.Version != 1 || cp.ID == "" || cp.RoomID == "" || key != matchPrefix+cp.ID || cp.DeadlineMS <= 0 {
			slog.Error("invalid checkpoint left for inspection", "key", key)
			continue
		}
		if _, e := m.GetInstance(cp.ID); e == nil {
			continue
		}
		i, err := NewGameInstanceForRoom(cp.ID, cp.RoomID)
		if err != nil {
			return err
		}
		i.initSchedule(m.handler)
		i.tasks, err = scheduler.Restore(cp.Tasks)
		if err != nil {
			i.cancel()
			slog.Error("invalid task snapshot left for inspection", "key", key, "error", err)
			continue
		}
		if cp.Results != nil {
			i.results = cp.Results
		}
		i.db, i.saved = db, raw
		i.createdAt, i.updatedAt = cp.CreatedAt, cp.UpdatedAt
		// Use one clock sample so conversion never truncates an extra millisecond.
		now := time.Now()
		i.deadline = now.Add(time.UnixMilli(cp.DeadlineMS).Sub(now))
		i.revision, i.players = cp.Revision, cp.Players
		for user, p := range i.players {
			p.Gateway = cp.Routes[user]
			i.players[user] = p
		}
		if err := i.restoreGameplay(cp.Gameplay); err != nil {
			i.cancel()
			slog.Error("invalid gameplay snapshot left for inspection", "key", key, "error", err)
			continue
		}
		i.state = StateRunning
		if cp.Pending != nil {
			if cp.Pending.InstanceID != cp.ID || cp.Pending.RoomID != cp.RoomID || cp.Pending.CompletionID != "game-completion:"+cp.ID || cp.Pending.CompletedAt.IsZero() {
				i.cancel()
				slog.Error("invalid pending completion left for inspection", "key", key)
				continue
			}
			i.state = StateFinishing
			i.completion = *cp.Pending
		} else {
			data, err := db.Get(ctx, "room:"+cp.RoomID).Bytes()
			if err != nil && err != redis.Nil {
				return err
			}
			var room struct {
				Status   string `json:"status"`
				Instance string `json:"gameInstanceId"`
			}
			if err == nil && json.Unmarshal(data, &room) != nil {
				i.cancel()
				slog.Error("invalid room left for inspection", "room", cp.RoomID)
				continue
			}
			if room.Status != "in_game" || room.Instance != cp.ID {
				if err := i.replaceLocked("", "delete"); err != nil {
					return err
				}
				i.cancel()
				continue
			}
		}
		m.mu.Lock()
		m.instances[i.id] = i
		m.loops.Add(1)
		m.mu.Unlock()
		slog.Info("restored match", "instance", i.id, "revision", i.revision, "pending", cp.Pending != nil)
		go m.runMatch(i, cp.Pending != nil)
	}
	return it.Err()
}
