package instance_test

import (
	"testing"
	"testing/synctest"

	"game/internal/character"
	"game/internal/economy"
	"game/internal/trade"
)

func TestDirectedMilitaryReservationAndTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		p, _ := i.BasePosition("b")
		productionOK(t, i.EstablishContact("a", "b", p))
		battle, err := i.StartBattle("contest", "a", "c", 0)
		productionOK(t, err)
		soldier := trade.Bundle{Military: []string{"1"}}
		_, err = i.TradeAction("g", "a", 1, "tradeCreate", trade.Action{Target: "b", Give: soldier})
		productionOK(t, err)
		if order6(i, "a", 2, battle, "deployBattle", "1") == nil {
			t.Fatal("deployed reserved soldier")
		}
		if _, err = i.TradeAction("g", "a", 2, "systemSell", trade.Action{Give: soldier}); err == nil {
			t.Fatal("sold reserved soldier")
		}
		_, err = i.TradeAction("g", "b", 1, "tradeAccept", trade.Action{ID: "t1"})
		productionOK(t, err)
		if order6(i, "a", 2, battle, "deployBattle", "1") == nil {
			t.Fatal("former owner deployed transferred soldier")
		}
		a, _ := i.Gameplay("a")
		b, _ := i.Gameplay("b")
		if a.Attributes().Population.Military != 0 || b.Attributes().Population.Military != 2 {
			t.Fatal("incorrect military population", a.Attributes(), b.Attributes())
		}
		seen := map[string]bool{}
		for _, c := range b.Roster() {
			if c.Template.Profession != character.Military {
				continue
			}
			if c.OwnerID != "b" || seen[c.ID] {
				t.Fatal("incorrect transferred identity", c)
			}
			seen[c.ID] = true
		}
		if len(seen) != 2 {
			t.Fatal("missing military", seen)
		}
	})
}

func TestMilitaryAcceptanceRequiresAvailableSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		p, _ := i.BasePosition("b")
		productionOK(t, i.EstablishContact("a", "b", p))
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 2}))
		_, err := i.AddCharacter("b", character.Military, 5)
		productionOK(t, err)
		offer := trade.Action{Target: "b", Give: trade.Bundle{Resources: economy.Inventory{0, 2}}, Want: trade.Bundle{Count: 2}}
		_, err = i.TradeAction("g", "a", 1, "tradeCreate", offer)
		productionOK(t, err)
		battle, err := i.StartBattle("contest", "b", "c", 0)
		productionOK(t, err)
		productionOK(t, order6(i, "b", 1, battle, "deployBattle", "1"))
		accept := func(seq uint64, ids ...string) error {
			_, err := i.TradeAction("g", "b", seq, "tradeAccept", trade.Action{ID: "t1", Give: trade.Bundle{Military: ids}})
			return err
		}
		for _, ids := range [][]string{nil, {"4"}, {"4", "4"}, {"4", "1"}} {
			if accept(2, ids...) == nil {
				t.Fatal("accepted missing, duplicate or deployed soldier", ids)
			}
			if w, _ := i.Wallet("b"); w.Resources[1] != 0 {
				t.Fatal("failed selection released escrow", w)
			}
		}
		productionOK(t, i.CancelBattle(battle))
		productionOK(t, accept(2, "4", "1"))
		if accept(3, "4", "1") == nil {
			t.Fatal("accepted twice")
		}
		a, _ := i.Gameplay("a")
		b, _ := i.Gameplay("b")
		if a.Attributes().Population.Military != 3 || b.Attributes().Population.Military != 0 {
			t.Fatal("incorrect roster after payment", a.Attributes(), b.Attributes())
		}
		if w, _ := i.Wallet("b"); w.Resources[1] != 2 {
			t.Fatal("incorrect payment", w)
		}
	})
}
