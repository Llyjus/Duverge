package instance_test

import (
	"testing"
	"testing/synctest"
	"time"

	"game/internal/economy"
	"game/internal/trade"
)

func TestFamineAuctionWithoutContact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		seller, _ := i.Wallet("a")
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -seller.Resources[0]}, economy.Change{Resource: economy.CrystalOre, Delta: 3}))
		lot := trade.Action{Give: trade.Bundle{Resources: economy.Inventory{0, 0, 3}}}
		if _, err := i.TradeAction("g", "a", 1, "auctionCreate", lot); err == nil {
			t.Fatal("auction before famine")
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		seller, _ = i.Wallet("a")
		if seller.FoodDebt != 30 || i.HasContact("a", "c") {
			t.Fatal("expected famine without contact", seller)
		}
		if _, err := i.TradeAction("g", "a", 1, "auctionCreate", trade.Action{Give: trade.Bundle{Resources: economy.Inventory{1}}}); err == nil {
			t.Fatal("auctioned food")
		}
		_, err := i.TradeAction("g", "a", 1, "auctionCreate", lot)
		productionOK(t, err)
		if _, err = i.TradeAction("g", "a", 2, "auctionBid", trade.Action{ID: "t1", Price: 1}); err == nil {
			t.Fatal("seller bid")
		}
		c, _ := i.Wallet("c")
		d, _ := i.Wallet("d")
		_, err = i.TradeAction("g", "c", 1, "auctionBid", trade.Action{ID: "t1", Price: 31})
		productionOK(t, err)
		if _, err = i.TradeAction("g", "a", 2, "auctionCancel", trade.Action{ID: "t1"}); err == nil {
			t.Fatal("cancelled after bid")
		}
		time.Sleep(4 * time.Second)
		if _, err = i.TradeAction("g", "d", 1, "auctionBid", trade.Action{ID: "t1", Price: 31}); err == nil {
			t.Fatal("late equal bid")
		}
		_, err = i.TradeAction("g", "d", 1, "auctionBid", trade.Action{ID: "t1", Price: 40})
		productionOK(t, err)
		if w, _ := i.Wallet("c"); w.Resources[0] != c.Resources[0] {
			t.Fatal("outbid funds retained", w)
		}
		time.Sleep(5*time.Second - time.Nanosecond)
		synctest.Wait()
		if w, _ := i.Wallet("d"); w.Resources[2] != 0 || w.Resources[0] != d.Resources[0]-40 {
			t.Fatal("settled before extended deadline", w)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		seller, _ = i.Wallet("a")
		winner, _ := i.Wallet("d")
		if seller.FoodDebt != 0 || seller.Resources[0] != 10 || seller.Resources[2] != 0 || winner.Resources[2] != 3 || winner.Resources[0] != d.Resources[0]-40 {
			t.Fatal("incorrect settlement", seller, winner)
		}
		if i.HasContact("a", "c") || i.HasContact("a", "d") {
			t.Fatal("auction created contact")
		}
	})
}
