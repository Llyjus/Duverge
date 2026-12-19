package instance_test

import (
	"encoding/json"
	"fmt"
	"game/internal/instance"
	"game/internal/tile"
	"testing"
	"testing/synctest"
	"time"
)

// Exercise the public match API and relative client views across two bases.
func TestPhase6BResourceTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c")
		a, _ := i.BasePosition("a")
		b, _ := i.BasePosition("b")
		m, _ := i.MapView("a")
		var farm tile.Position
		for _, v := range m.Tiles {
			if v.InfiniteCrop {
				farm = tile.Position{X: a.X + v.X, Y: a.Y + v.Y}
				break
			}
		}
		productionOK(t, i.SetRiverCrossing("b", "bridge", true))
		for count := 0; !i.CanUseTile("b", farm); count++ {
			frontier := i.ExplorationFrontier("b")
			if count > 4096 || len(frontier) == 0 {
				t.Fatal("unreachable")
			}
			best := frontier[0]
			for _, p := range frontier {
				if p.Distance(farm) < best.Distance(farm) {
					best = p
				}
			}
			productionOK(t, i.ScoutTile("b", best))
		}
		check := func(user string, base tile.Position, state string, own bool) uint64 {
			t.Helper()
			v, _ := i.MapView(user)
			for _, x := range v.Tiles {
				if x.X == farm.X-base.X && x.Y == farm.Y-base.Y {
					if x.Control != state || x.MineOwner != own || x.TileRevision == 0 {
						t.Fatal(user, x)
					}
					if state == "protected" && x.ProtectedUntil != time.Now().Add(time.Minute).UnixMilli() {
						t.Fatal(x)
					}
					return x.TileRevision
				}
			}
			t.Fatal("missing crop")
			return 0
		}
		rev := check("a", a, "unclaimed", false)
		act := func(user string, base tile.Position, kind string, revision uint64) {
			t.Helper()
			data := fmt.Appendf(nil, `{"x":%d,"y":%d,"tile_revision":%d,"character_id":"2"}`, farm.X-base.X, farm.Y-base.Y, revision)
			_, err := i.ProductionAction("g", user, 1, kind, data)
			productionOK(t, err)
		}
		act("a", a, "assignProduction", rev)
		time.Sleep(time.Second)
		act("b", b, "contestResource", check("b", b, "controlled", false))
		check("a", a, "contested", true)
		check("b", b, "contested", false)
		if v, _ := i.View("c", "c"); v.Fields["battles"] != nil {
			t.Fatal("third party")
		}
		frames := make(chan instance.Delivery, 32)
		for _, user := range []string{"a", "b"} {
			i.EnableViews(user, "g", func(d instance.Delivery) {
				if d.Topic == "productionUpdate" {
					frames <- d
				}
			})
		}
		synctest.Wait()
		if len(frames) != 2 {
			t.Fatal("missing production snapshots")
		}
		for range 2 {
			d := <-frames
			var body struct {
				Workers []struct {
					Status   string
					Eligible bool
				}
			}
			productionOK(t, json.Unmarshal(d.Payload, &body))
			if len(body.Workers) != 1 || body.Workers[0].Status != "contested" || body.Workers[0].Eligible {
				t.Fatal(d.Viewer, body)
			}
		}
		productionOK(t, order6(i, "b", 2, "1", "deployBattle", "1"))
		productionOK(t, order6(i, "b", 3, "1", "confirmBattle"))
		productionOK(t, order6(i, "a", 2, "1", "abandonBattle"))
		check("a", a, "protected", false)
		check("b", b, "protected", true)
		if i.RecallProducer("a", farm) == nil {
			t.Fatal("former owner")
		}
		productionOK(t, i.RecallProducer("b", farm))
		check("b", b, "protected", true)
		time.Sleep(time.Minute)
		synctest.Wait()
		check("a", a, "unclaimed", false)
	})
}
