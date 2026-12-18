package operation

import (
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
