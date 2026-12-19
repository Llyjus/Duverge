package instance

import (
	"context"
	"encoding/json"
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

func TestTechnologyRestore(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	i.db = db
	scoutOK(t, i.GrantCatalyst("a", "item", "character"))
	scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 30}))
	_, e := i.UpgradeTechnology("g", "a", 1, 1, "")
	scoutOK(t, e)
	saved := i.saved
	recoverMatch := func(raw string) *Manager {
		cache.Set("game_match:i", raw)
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		scoutOK(t, m.Recover(t.Context(), db))
		t.Cleanup(func() { m.StopAll(context.Background()) })
		return m
	}
	for _, corruption := range []string{"unknown", "gap", "material"} {
		var cp checkpoint
		scoutOK(t, json.Unmarshal([]byte(saved), &cp))
		s := cp.Private.Technologies["a"]
		switch corruption {
		case "unknown":
			cp.Private.Technologies["intruder"] = s
		case "gap":
			s.Level = 3
			cp.Private.Technologies["a"] = s
		case "material":
			s.History[0].Material = "mana_stone"
		}
		raw, e := json.Marshal(cp)
		scoutOK(t, e)
		if recoverMatch(string(raw)).GetInstanceCount() != 0 {
			t.Fatal("accepted", corruption)
		}
	}
	m := recoverMatch(saved)
	j, e := m.GetInstance("i")
	scoutOK(t, e)
	if s, _ := j.Technology("a"); s.Level != 1 || s.Catalysts["item"] != "character" {
		t.Fatal(s)
	}
	if s, _ := j.Technology("b"); s.Level != 0 {
		t.Fatal(s)
	}
	balance5(t, j, "a", economy.OriginOre, 0)
	if _, e = j.UpgradeTechnology("g", "a", 1, 1, ""); e == nil {
		t.Fatal("replay")
	}
}
