package operation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestOrphanFence(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"roomId":"r","status":"in_game","hosterId":"u","userIds":["u"],"gameInstanceId":"i"}`)
	missing := ""
	active := `{"Version":1,"ID":"i","RoomID":"r","DeadlineMS":50000}`
	cache.Set("game_match:i", active)
	if orphanCandidate(active, "r", "i", time.UnixMilli(49999)) {
		t.Fatal("unexpired match selected")
	}
	if !orphanCandidate(active, "r", "i", time.UnixMilli(50000)) {
		t.Fatal("expired match not selected")
	}
	if err := endGame(db, "r", nil, "i", "game-completion:i", &missing); !errors.Is(err, redis.TxFailedErr) {
		t.Fatalf("late checkpoint not protected: %v", err)
	}
	if cache.Exists("game_completion:game-completion:i") {
		t.Fatal("unexpected settlement")
	}
	cache.Del("game_match:i")
	if err := endGame(db, "r", nil, "i", "game-completion:i", &missing); err != nil {
		t.Fatal(err)
	}
	if !cache.Exists("game_completion:game-completion:i") {
		t.Fatal("missing marker")
	}
	cache.Set("room:r", `{"roomId":"r","status":"in_game","hosterId":"u","userIds":["u"],"gameInstanceId":"next"}`)
	if err := CompleteGame(db, "r", "i", "game-completion:i"); err != nil {
		t.Fatal(err)
	}
	r, err := GetRoom(db, "r")
	if err != nil || r.GameInstanceID != "next" {
		t.Fatal("late replay reset a new match", r, err)
	}
}

func TestMemoryOrphanRecheck(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"roomId":"r","status":"in_game","hosterId":"u","userIds":["u"],"gameInstanceId":"i"}`)
	raw := `{"Version":2,"ID":"i","RoomID":"r","ServerID":"s","State":"running","DeadlineMS":50000}`
	cache.Set("game_match:i", raw)
	cache.Set("game_server:s", "s")
	if err := endGame(db, "r", nil, "i", "game-completion:i", &raw); !errors.Is(err, redis.TxFailedErr) {
		t.Fatal("ignored live heartbeat", err)
	}
	cache.Del("game_server:s")
	pending := `{"Version":2,"ID":"i","RoomID":"r","ServerID":"s","State":"pending","Pending":{}}`
	cache.Set("game_match:i", pending)
	if orphanCandidate(pending, "r", "i", time.Now()) {
		t.Fatal("selected pending")
	}
	if err := endGame(db, "r", nil, "i", "game-completion:i", &raw); !errors.Is(err, redis.TxFailedErr) {
		t.Fatal("ignored replacement", err)
	}
	cache.Set("game_match:i", raw)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); WatchOrphans(ctx, db, 80*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	time.Sleep(40 * time.Millisecond)
	if !cache.Exists("game_match:i") {
		t.Fatal("ignored grace period")
	}
	limit := time.Now().Add(2 * time.Second)
	for cache.Exists("game_match:i") && time.Now().Before(limit) {
		time.Sleep(10 * time.Millisecond)
	}
	r, err := GetRoom(db, "r")
	if err != nil || r == nil || r.GameInstanceID != "" || r.Status != "waiting" || cache.Exists("game_match:i") || !cache.Exists("game_completion:game-completion:i") {
		t.Fatal("orphan not cleaned", r, err)
	}
}

func TestUnlimitedCheckpointHasNoOrphanDeadline(t *testing.T) {
	raw := `{"Version":1,"ID":"i","RoomID":"r","DeadlineMS":0}`
	if orphanCandidate(raw, "r", "i", time.Now().AddDate(50, 0, 0)) || !orphanCandidate(raw, "r", "other", time.Now()) {
		t.Fatal("deadline-free checkpoint lost room ownership fencing")
	}
}
