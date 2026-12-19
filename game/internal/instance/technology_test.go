package instance

import (
	"game/internal/economy"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
)

func TestTechnologyCheckpointRollback(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a")
	defer i.Stop()
	i.db = db
	scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 30}))
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if _, e := i.UpgradeTechnology("g", "a", 1, 1, ""); e == nil {
		t.Fatal("failed write accepted")
	}
	if s, _ := i.Technology("a"); s.Level != 0 {
		t.Fatal(s)
	}
	balance5(t, i, "a", economy.OriginOre, 30)
	cache.Set("game_match:i", saved)
	_, e := i.UpgradeTechnology("g", "a", 1, 1, "")
	scoutOK(t, e)
	balance5(t, i, "a", economy.OriginOre, 0)
}
