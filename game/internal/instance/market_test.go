package instance

import (
	"context"
	"testing"
	"time"

	"game/internal/economy"
	"game/internal/trade"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestDirectedTradeRollbackAndRecovery(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	i.db = db
	p, _ := i.BasePosition("b")
	scoutOK(t, i.EstablishContact("a", "b", p))
	scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 7}))
	scoutOK(t, i.ApplyResources("b", economy.Change{Resource: economy.CrystalOre, Delta: 3}))
	offer := trade.Action{Target: "b", Give: trade.Bundle{Resources: economy.Inventory{0, 7}}, Want: trade.Bundle{Resources: economy.Inventory{0, 0, 3}}}
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if _, err := i.TradeAction("g", "a", 1, "tradeCreate", offer); err == nil {
		t.Fatal("stale create committed")
	}
	if i.private.Market.Serial != 0 || len(i.private.Market.Queue.Events) != 0 || i.private.Wallets["a"].Resources[1] != 7 || i.players["a"].Sequence != 0 {
		t.Fatal("failed create retained escrow or sequence")
	}
	if _, ok := i.tasks.Get(marketTask); ok {
		t.Fatal("stale timer")
	}
	cache.Set("game_match:i", saved)
	_, err := i.TradeAction("g", "a", 1, "tradeCreate", offer)
	scoutOK(t, err)
	ev, ok := i.private.Market.Queue.Find("t1")
	if !ok || ev.Deadline.Sub(ev.StartedAt) != 10*time.Second {
		t.Fatal(ev)
	}
	saved = i.saved
	cache.Set("game_match:i", "conflict")
	accept := trade.Action{ID: "t1"}
	if _, err = i.TradeAction("g", "b", 1, "tradeAccept", accept); err == nil {
		t.Fatal("stale accept committed")
	}
	a, b := i.private.Wallets["a"].Resources, i.private.Wallets["b"].Resources
	if a[1] != 0 || a[2] != 0 || b[1] != 0 || b[2] != 3 || len(i.private.Market.History) != 0 || i.players["b"].Sequence != 0 || !i.marketDue().Equal(ev.Deadline) {
		t.Fatal("failed accept lost escrow or transferred assets", a, b)
	}
	cache.Set("game_match:i", saved)
	m := NewTimedManager(0, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	scoutOK(t, m.Recover(t.Context(), db))
	j, err := m.GetInstance("i")
	scoutOK(t, err)
	j.mu.RLock()
	due := j.marketDue()
	j.mu.RUnlock()
	if !due.Equal(ev.Deadline) {
		t.Fatal("recovery changed deadline", due)
	}
	_, err = j.TradeAction("g", "b", 1, "tradeAccept", accept)
	scoutOK(t, err)
	j.mu.RLock()
	defer j.mu.RUnlock()
	a, b = j.private.Wallets["a"].Resources, j.private.Wallets["b"].Resources
	if a[1] != 0 || a[2] != 3 || b[1] != 7 || b[2] != 0 || len(j.private.Market.Offers) != 0 {
		t.Fatal("incorrect settlement", a, b)
	}
	for _, u := range []string{"a", "b"} {
		h := j.private.Market.History[u]
		if len(h) != 1 || h[0].ID != "t1" || h[0].Status != "accepted" {
			t.Fatal(u, h)
		}
	}
	if _, ok := j.tasks.Get(marketTask); ok {
		t.Fatal("settled timer retained")
	}
}
