package instance

import (
	"testing"
	"testing/synctest"
	"time"

	"game/internal/economy"
	"game/internal/trade"
)

func TestSiegePrecedesTradeExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c")
		defer i.Stop()
		scoutOK(t, i.SetCharacterModifier("a", "a:1", 5900))
		scoutOK(t, i.ApplyResources("b", economy.Change{Resource: economy.OriginOre, Delta: 30}))
		p, _ := i.BasePosition("c")
		scoutOK(t, i.EstablishContact("b", "c", p))
		_, err := i.AttackBase("g", "a", 1, target6C(t, i, "a", "b"))
		scoutOK(t, err)
		scoutOK(t, fight6(i, "a", "deployBattle", 2))
		waitScout(5 * time.Second)
		_, err = i.TradeAction("g", "b", 1, "tradeCreate", trade.Action{Target: "c", Give: trade.Bundle{Resources: economy.Inventory{0, 30}}})
		scoutOK(t, err)
		balance5(t, i, "b", economy.OriginOre, 0)
		waitScout(10 * time.Second)
		i.mu.Lock()
		err = i.flushResources(time.Now())
		i.mu.Unlock()
		scoutOK(t, err)
		balance5(t, i, "a", economy.OriginOre, 15)
		balance5(t, i, "b", economy.OriginOre, 15)
		if h := i.private.Market.History["b"]; len(h) != 1 || h[0].Status != "cancelled" {
			t.Fatal("trade expired before siege", h)
		}
		if _, ok := i.GetTask(marketTask); ok {
			t.Fatal("leftover deadline")
		}
	})
}

func TestOnlyReservedArmyCannotStartSiege(t *testing.T) {
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	target := target6C(t, i, "a", "b")
	p, _ := i.BasePosition("b")
	scoutOK(t, i.EstablishContact("a", "b", p))
	_, err := i.TradeAction("g", "a", 1, "tradeCreate", trade.Action{Target: "b", Give: trade.Bundle{Military: []string{"1"}}})
	scoutOK(t, err)
	if _, err = i.AttackBase("g", "a", 2, target); err == nil {
		t.Fatal("no available attackers")
	}
	_, err = i.TradeAction("g", "a", 2, "tradeCancel", trade.Action{ID: "t1"})
	scoutOK(t, err)
	_, err = i.AttackBase("g", "a", 3, target)
	scoutOK(t, err)
}
func TestAuctionRestartsAfterLossOfLeader(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -150}, economy.Change{Resource: economy.OriginOre, Delta: 2}))
		waitScout(10 * time.Second)
		_, err := i.TradeAction("g", "a", 1, "auctionCreate", trade.Action{Give: trade.Bundle{Resources: economy.Inventory{0, 2}}})
		scoutOK(t, err)
		_, err = i.TradeAction("g", "b", 1, "auctionBid", trade.Action{ID: "t1", Price: 20})
		scoutOK(t, err)
		waitScout(4 * time.Second)
		scoutOK(t, i.privateEdit("b", func(at time.Time) error { return i.releaseMarket("b", false, at) }))
		food5b(t, i, "b", 120, 0)
		waitScout(4 * time.Second)
		_, err = i.TradeAction("g", "c", 1, "auctionBid", trade.Action{ID: "t1", Price: 1})
		scoutOK(t, err)
		waitScout(5 * time.Second)
		balance5(t, i, "c", economy.OriginOre, 2)
	})
}
