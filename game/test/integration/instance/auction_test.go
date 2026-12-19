package instance

import (
	"testing"
	"time"

	"game/internal/economy"
	"game/internal/trade"
)

func TestAuctionSameTimeRanking(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -150}, economy.Change{Resource: economy.OriginOre, Delta: 2}))
		waitScout(10 * time.Second)
		food5b(t, i, "a", 0, 30)
		_, err := i.TradeAction("g", "a", 1, "auctionCreate", trade.Action{Give: trade.Bundle{Resources: economy.Inventory{0, 2}}})
		scoutOK(t, err)
		winner, loser := "b", "c"
		if trade.Precedes(i.worldRecord.Seed, "t1", 1, loser, winner) {
			winner, loser = loser, winner
		}
		bid := trade.Action{ID: "t1", Price: 40}
		_, err = i.TradeAction("g", loser, 1, "auctionBid", bid)
		scoutOK(t, err)
		_, err = i.TradeAction("g", winner, 1, "auctionBid", bid)
		scoutOK(t, err)
		if _, err = i.TradeAction("g", loser, 2, "auctionBid", bid); err == nil {
			t.Fatal("tie reversed by retry")
		}
		food5b(t, i, loser, 120, 0)
		food5b(t, i, winner, 80, 0)
		waitScout(5 * time.Second)
		food5b(t, i, "a", 10, 0)
		w, _ := i.Wallet(winner)
		if w.Resources[1] != 2 {
			t.Fatal("wrong winner", winner, w)
		}
		i.mu.RLock()
		defer i.mu.RUnlock()
		h := i.private.Market.History["a"]
		if len(h) != 1 || h[0].Status != "sold" || len(i.private.Market.Offers) != 0 {
			t.Fatal(h)
		}
	})
}

func TestAuctionPriorityAndUnsoldRefund(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -150}, economy.Change{Resource: economy.OriginOre, Delta: 2}))
		p, _ := i.BasePosition("c")
		scoutOK(t, i.EstablishContact("b", "c", p))
		waitScout(10 * time.Second)
		for _, pair := range [][2]string{{"b", "c"}, {"c", "b"}} {
			_, err := i.TradeAction("g", pair[0], 1, "tradeCreate", trade.Action{Target: pair[1], Give: foodLot(1)})
			scoutOK(t, err)
		}
		lot := trade.Action{Give: trade.Bundle{Resources: economy.Inventory{0, 2}}}
		_, err := i.TradeAction("g", "a", 1, "auctionCreate", lot)
		scoutOK(t, err)
		if _, err = i.TradeAction("g", "d", 1, "auctionBid", trade.Action{ID: "t3", Price: 1}); err == nil {
			t.Fatal("auction preempted running trade")
		}
		_, err = i.TradeAction("g", "c", 2, "tradeReject", trade.Action{ID: "t1"})
		scoutOK(t, err)
		if _, err = i.TradeAction("g", "b", 2, "tradeAccept", trade.Action{ID: "t2"}); err == nil {
			t.Fatal("waiting trade bypassed auction")
		}
		waitScout(5 * time.Second)
		w, _ := i.Wallet("a")
		if w.Resources[1] != 2 {
			t.Fatal("unsold lot not returned", w)
		}
		_, err = i.TradeAction("g", "b", 2, "tradeAccept", trade.Action{ID: "t2"})
		scoutOK(t, err)
		_, err = i.TradeAction("g", "a", 2, "auctionCreate", lot)
		scoutOK(t, err)
		_, err = i.TradeAction("g", "a", 3, "auctionCancel", trade.Action{ID: "t4"})
		scoutOK(t, err)
		if w, _ = i.Wallet("a"); w.Resources[1] != 2 {
			t.Fatal("cancelled lot not returned", w)
		}
	})
}
