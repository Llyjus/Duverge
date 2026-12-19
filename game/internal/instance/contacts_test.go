package instance

import (
	"game/internal/economy"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
)

func TestFirstContactRollback(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	i.db = db
	scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 1}))
	saved := i.saved
	p, _ := i.BasePosition("b")
	cache.Set("game_match:i", "conflict")
	if i.EstablishContact("a", "b", p) == nil || i.HasContact("a", "b") {
		t.Fatal("failed commit left a contact")
	}
	cache.Set("game_match:i", saved)
	scoutOK(t, i.EstablishContact("a", "b", p))
	if !i.HasContact("b", "a") {
		t.Fatal("retry failed")
	}
}
