package instance_test

import (
	"testing"
	"testing/synctest"
	"time"

	"game/internal/character"
	"game/internal/economy"
	"game/internal/instance"
	"game/internal/tile"
)

func productionOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The generated world guarantees both resources within three steps of spawn.
func productionSites(t *testing.T, i *instance.GameInstance) (tile.Position, tile.Position) {
	t.Helper()
	base, _ := i.BasePosition("a")
	for step := 0; step <= 3; step++ {
		view, _ := i.MapView("a")
		farm, mine := base, base
		for _, v := range view.Tiles {
			p := tile.Position{X: base.X + v.X, Y: base.Y + v.Y}
			if !i.CanUseTile("a", p) {
				continue
			}
			if v.InfiniteCrop && v.Crop == tile.Berry {
				farm = p
			}
			if v.OriginOre > 0 {
				mine = p
			}
		}
		if farm != base && mine != base {
			return farm, mine
		}
		for _, p := range i.ExplorationFrontier("a") {
			if p.Distance(base) <= 3 {
				productionOK(t, i.ScoutTile("a", p))
			}
		}
	}
	t.Fatal("missing starting resources")
	return base, base
}

func TestContinuousProduction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i, err := instance.NewGameInstanceForRoom("i", "r")
		productionOK(t, err)
		productionOK(t, i.Start())
		defer i.Stop()
		_, err = i.Join("g", "r", "a")
		productionOK(t, err)
		seedRoles(t, i, "a")
		productionOK(t, i.SetConsumptionInterval("a", 2*time.Minute))
		farm, mine := productionSites(t, i)
		fast, err := i.AddCharacter("a", character.Production, 5)
		productionOK(t, err)
		productionOK(t, i.SetProductionEfficiency("a", fast.ID, 300))
		productionOK(t, i.AssignProducer("a", "a:2", farm))
		check := func(food, ore int64) {
			t.Helper()
			synctest.Wait()
			_, err := i.Reconnect("g", "a")
			productionOK(t, err)
			w, _ := i.Wallet("a")
			f, _ := w.Resources.Get(economy.Food)
			m, _ := w.Resources.Get(economy.OriginOre)
			if f != food || m != ore {
				t.Fatalf("got food %d ore %d, want %d %d", f, m, food, ore)
			}
		}
		time.Sleep(5 * time.Second)
		if i.SwapProducers("a", farm, mine) == nil || i.ReplaceProducer("a", "a:2", farm) == nil {
			t.Fatal("accepted empty swap or non-idle replacement")
		}
		productionOK(t, i.ReplaceProducer("a", fast.ID, farm))
		time.Sleep(5 * time.Second)
		productionOK(t, i.AssignProducer("a", "a:2", mine))
		check(330, 0)
		time.Sleep(5 * time.Second)
		if i.ReplaceProducer("a", "a:2", farm) == nil || i.SwapProducers("a", mine, mine) == nil {
			t.Fatal("accepted busy replacement or self swap")
		}
		productionOK(t, i.SwapProducers("a", farm, mine))
		time.Sleep(5 * time.Second)
		check(360, 6)
		time.Sleep(5 * time.Second)
		productionOK(t, i.RecallProducer("a", farm))
		productionOK(t, i.AssignProducer("a", "a:2", farm))
		time.Sleep(5 * time.Second)
		check(360, 15)
		time.Sleep(5 * time.Second)
		productionOK(t, i.RecallProducer("a", mine))
		productionOK(t, i.TransferProducer("a", farm, mine))
		time.Sleep(5 * time.Second)
		check(360, 15)
		productionOK(t, i.AssignProducer("a", fast.ID, farm))
		time.Sleep(5 * time.Second)
		productionOK(t, i.ConcealRegion("a", []tile.Position{farm}))
		if i.SwapProducers("a", mine, farm) == nil {
			t.Fatal("swapped a trapped worker")
		}
		productionOK(t, i.ScoutTile("a", farm))
		time.Sleep(5 * time.Second)
		check(360, 18)
		time.Sleep(10 * time.Second)
		check(405, 21)
	})
}
