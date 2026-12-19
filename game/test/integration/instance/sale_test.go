package instance

import (
	"testing"
	"testing/synctest"

	"game/internal/character"
	"game/internal/economy"
	"game/internal/trade"
)

func TestSystemSaleRates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b")
		defer i.Stop()
		want := int64(150)
		for j, rate := range []int64{5, 10, 100, 200, 400, 500} {
			resource := economy.ID(j + 2)
			scoutOK(t, i.ApplyResources("a", economy.Change{Resource: resource, Delta: 3}))
			var give trade.Bundle
			give.Resources[j+1] = 2
			_, err := i.TradeAction("g", "a", uint64(j+1), "systemSell", trade.Action{Give: give})
			scoutOK(t, err)
			want += 2 * rate
			balance5(t, i, "a", resource, 1)
			balance5(t, i, "a", economy.Food, want)
		}
	})
}

func TestSystemSaleAtomicMilitaryPopulation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b")
		defer i.Stop()
		_, err := i.AddCharacter("a", character.Military, 5)
		scoutOK(t, err)
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 1}))
		sell := func(give trade.Bundle) error {
			_, err := i.TradeAction("g", "a", 1, "systemSell", trade.Action{Give: give})
			return err
		}
		for _, give := range []trade.Bundle{
			{Resources: economy.Inventory{1, 1}, Military: []string{"1"}},
			{Resources: economy.Inventory{0, 2}, Military: []string{"1"}},
			{Military: []string{"1", "1"}},
			{Military: []string{"1", "2"}},
		} {
			if sell(give) == nil {
				t.Fatal("accepted invalid sale", give)
			}
			balance5(t, i, "a", economy.Food, 150)
			balance5(t, i, "a", economy.OriginOre, 1)
			if p, _ := i.Gameplay("a"); p.Attributes().Population.Military != 2 {
				t.Fatal("rejected sale changed roster")
			}
		}
		scoutOK(t, sell(trade.Bundle{Resources: economy.Inventory{0, 1}, Military: []string{"1", "4"}}))
		balance5(t, i, "a", economy.Food, 175)
		balance5(t, i, "a", economy.OriginOre, 0)
		if p, _ := i.Gameplay("a"); p.Attributes().Population.Military != 0 {
			t.Fatal("sold troops still counted")
		}
	})
}
