package operation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"room/internal/entity"
)

// WatchOrphans is enabled only when Game shares the Redis checkpoint store.
// SCAN is incremental. A transient Redis error never counts as evidence of loss.
func WatchOrphans(ctx context.Context, db *redis.Client, grace time.Duration) {
	tick := time.NewTicker(min(5*time.Second, grace/2))
	defer tick.Stop()
	type observation struct {
		since time.Time
		raw   string
	}
	seen := map[string]observation{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			next := map[string]observation{}
			missing := map[string]bool{}
			rooms := db.Scan(ctx, 0, "room:*", 100).Iterator()
			for rooms.Next(ctx) {
				key := rooms.Val()
				raw, err := db.Get(ctx, key).Bytes()
				if err != nil {
					continue
				}
				var r entity.Room
				if json.Unmarshal(raw, &r) != nil || r.Status != entity.RoomStatusInGame || r.GameInstanceID == "" {
					continue
				}
				room := strings.TrimPrefix(key, "room:")
				id := r.GameInstanceID
				snapshot, err := db.Get(ctx, "game_match:"+id).Result()
				if err != nil && err != redis.Nil {
					continue
				}
				if !orphanCandidate(snapshot, room, id, now) {
					continue
				}
				if key := orphanLease(snapshot); key != "" {
					if _, checked := missing[key]; !checked {
						n, err := db.Exists(ctx, key).Result()
						missing[key] = err == nil && n == 0
					}
					if !missing[key] {
						continue
					}
				}
				observed := time.Now()
				previous, ok := seen[id]
				if !ok || previous.raw != snapshot {
					previous = observation{observed, snapshot}
				}
				next[id] = previous
				if observed.Sub(previous.since) < grace {
					continue
				}
				err = endGame(db, room, nil, id, "game-completion:"+id, &snapshot)
				if err == nil {
					slog.Info("reclaimed orphan room", "room", room, "instance", id)
				} else if !errors.Is(err, redis.TxFailedErr) && !errors.Is(err, ErrGameInstanceMismatch) {
					slog.Warn("orphan cleanup failed", "error", err)
				}
			}
			if err := rooms.Err(); err != nil {
				slog.Warn("room scan failed", "error", err)
			}
			seen = next
		}
	}
}

type matchHeader struct {
	Version                     int
	RoomID, ID, State, ServerID string
	DeadlineMS                  int64
	Pending                     json.RawMessage
}

func orphanLease(raw string) string {
	var cp matchHeader
	if json.Unmarshal([]byte(raw), &cp) == nil && cp.Version == 2 && cp.ServerID != "" {
		return "game_server:" + cp.ServerID
	}
	return ""
}

func orphanCandidate(raw, room, id string, now time.Time) bool {
	if raw == "" {
		return true
	}
	var cp matchHeader
	if json.Unmarshal([]byte(raw), &cp) != nil {
		return false
	}
	switch cp.Version {
	case 1:
		return cp.RoomID != room || cp.ID != id || (cp.DeadlineMS != 0 && cp.DeadlineMS <= now.UnixMilli())
	case 2:
		// Only reclaim running matches. Pending is the durable completion outbox.
		return cp.RoomID == room && cp.ID == id && cp.State == "running" && cp.ServerID != "" && len(cp.Pending) == 0
	default:
		return false
	}
}
