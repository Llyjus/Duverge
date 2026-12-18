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
	seen := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			next := map[string]time.Time{}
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
				since, ok := seen[id]
				if !ok {
					since = now
				}
				next[id] = since
				if now.Sub(since) < grace {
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

func orphanCandidate(raw, room, id string, now time.Time) bool {
	if raw == "" {
		return true
	}
	var cp struct {
		Version    int
		RoomID, ID string
		DeadlineMS int64
	}
	// Do not destroy records written by a newer schema.
	if json.Unmarshal([]byte(raw), &cp) != nil || cp.Version != 1 {
		return false
	}
	return cp.RoomID != room || cp.ID != id || cp.DeadlineMS <= now.UnixMilli()
}
