package instance_test

import (
	"testing"
	"testing/synctest"
	"time"

	"game/internal/economy"
	"game/internal/trade"
)

func TestDirectedTradeContactAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 6}))
		offer := trade.Action{Target: "b", Give: trade.Bundle{Resources: economy.Inventory{0, 6}}, Want: trade.Bundle{Resources: economy.Inventory{0, 0, 4}}}
		if _, err := i.TradeAction("g", "a", 1, "tradeCreate", offer); err == nil {
			t.Fatal("teammate bypassed contact")
		}
		p, _ := i.BasePosition("b")
		productionOK(t, i.EstablishContact("a", "b", p))
		_, err := i.TradeAction("g", "a", 1, "tradeCreate", offer)
		productionOK(t, err)
		if w, _ := i.Wallet("a"); w.Resources[1] != 0 {
			t.Fatal("escrow missing")
		}
		accept := trade.Action{ID: "t1"}
		if _, err = i.TradeAction("g", "c", 1, "tradeAccept", accept); err == nil {
			t.Fatal("outsider accepted")
		}
		if _, err = i.TradeAction("g", "b", 1, "tradeAccept", accept); err == nil {
			t.Fatal("unfunded acceptance")
		}
		productionOK(t, i.ApplyResources("b", economy.Change{Resource: economy.CrystalOre, Delta: 4}))
		_, err = i.TradeAction("g", "b", 1, "tradeAccept", accept)
		productionOK(t, err)
		if _, err = i.TradeAction("g", "b", 2, "tradeAccept", accept); err == nil {
			t.Fatal("offer settled twice")
		}
		a, _ := i.Wallet("a")
		b, _ := i.Wallet("b")
		if a.Resources[2] != 4 || b.Resources[1] != 6 || a.Resources[1] != 0 || b.Resources[2] != 0 {
			t.Fatal(a, b)
		}
	})
}

func TestDirectedTradeWaitingAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		p, _ := i.BasePosition("b")
		productionOK(t, i.EstablishContact("a", "b", p))
		productionOK(t, i.EstablishContact("c", "b", p))
		offer := trade.Action{Target: "b", Give: trade.Bundle{Resources: economy.Inventory{0, 2}}}
		for _, u := range []string{"a", "c"} {
			productionOK(t, i.ApplyResources(u, economy.Change{Resource: economy.OriginOre, Delta: 4}))
			_, err := i.TradeAction("g", u, 1, "tradeCreate", offer)
			productionOK(t, err)
		}
		if _, err := i.TradeAction("g", "a", 2, "tradeCreate", offer); err == nil {
			t.Fatal("duplicate pair admitted")
		}
		time.Sleep(10*time.Second - time.Nanosecond)
		if _, err := i.TradeAction("g", "b", 1, "tradeAccept", trade.Action{ID: "t2"}); err == nil {
			t.Fatal("accepted queued offer")
		}
		time.Sleep(time.Nanosecond)
		if _, err := i.TradeAction("g", "b", 1, "tradeAccept", trade.Action{ID: "t1"}); err == nil {
			t.Fatal("accepted at expiry")
		}
		a, _ := i.Wallet("a")
		c, _ := i.Wallet("c")
		if a.Resources[1] != 4 || c.Resources[1] != 2 {
			t.Fatal("wrong expiry refund", a, c)
		}
		time.Sleep(9 * time.Second)
		_, err := i.TradeAction("g", "b", 1, "tradeReject", trade.Action{ID: "t2"})
		productionOK(t, err)
		if c, _ = i.Wallet("c"); c.Resources[1] != 4 {
			t.Fatal("rejected offer not refunded")
		}
	})
}
