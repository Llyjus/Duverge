package instance_test

import (
	"encoding/json"
	"fmt"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/instance"
	"game/internal/tile"
	"game/internal/visibility"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func scoutBase6C(t *testing.T, i *instance.GameInstance, u, v string) tile.Position {
	t.Helper()
	p, _ := i.BasePosition(v)
	productionOK(t, i.SetRiverCrossing(u, "bridge-"+v, true))
	for !i.CanUseTile(u, p) {
		frontier := i.ExplorationFrontier(u)
		if len(frontier) == 0 {
			t.Fatal("no path")
		}
		best := frontier[0]
		for _, q := range frontier {
			if q.Distance(p) < best.Distance(p) {
				best = q
			}
		}
		productionOK(t, i.ScoutTile(u, best))
	}
	return p
}
func attack6C(i *instance.GameInstance, u, v string, seq uint64) error {
	p, _ := i.BasePosition(v)
	base, _ := i.BasePosition(u)
	_, e := i.AttackBase("g", u, seq, fmt.Appendf(nil, `{"x":%d,"y":%d}`, p.X-base.X, p.Y-base.Y))
	return e
}
func TestPhase6CVisibility(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c", "d")
		target, _ := i.BasePosition("b")
		productionOK(t, i.DiscoverTile("d", target))
		if attack6C(i, "d", "b", 1) == nil || attack6C(i, "a", "b", 1) == nil {
			t.Fatal("unscouted attack")
		}
		scoutBase6C(t, i, "a", "b")
		scoutBase6C(t, i, "c", "b")
		g := grant3b(visibility.BaseHP)
		if i.Grant(g) == nil {
			t.Fatal("hp grant")
		}
		g.Fields = visibility.All
		productionOK(t, i.Grant(g))
		if i.CanView("a", "b", visibility.BaseHP) {
			t.Fatal("all disclosed hp")
		}
		check := func(expected string) {
			t.Helper()
			for _, u := range []string{"a", "b", "c", "d"} {
				base, _ := i.BasePosition(u)
				v, _ := i.MapView(u)
				found := false
				for _, x := range v.Tiles {
					if x.X != target.X-base.X || x.Y != target.Y-base.Y {
						continue
					}
					found = true
					if u == "d" {
						if x.Knowledge != fog.Discovered || x.BaseStatus != "" || x.ProtectedUntil != 0 {
							t.Fatal(x)
						}
						continue
					}
					if x.Knowledge != fog.Scouted || x.BaseStatus != expected || (x.ProtectedUntil > 0) != (expected == "protected") {
						t.Fatal(u, x, expected)
					}
				}
				if !found {
					t.Fatal(u)
				}
				view, _ := i.View(u, "b")
				if _, ok := view.Fields["base_hp"]; ok != (u == "b") {
					t.Fatal(u, view)
				}
				if u == "c" || u == "d" {
					own, _ := i.View(u, u)
					if own.Fields["battles"] != nil || own.Fields["battle_results"] != nil {
						t.Fatal("spectator leak")
					}
				}
			}
		}
		check("normal")
		productionOK(t, i.SetBaseFoodConsumption("c", 0))
		productionOK(t, attack6C(i, "a", "b", 1))
		check("under_attack")
		for _, u := range []string{"a", "b", "c"} {
			productionOK(t, i.ConcealRegion(u, []tile.Position{target}))
		}
		check("under_attack")
		if attack6C(i, "c", "b", 1) == nil {
			t.Fatal("parallel attack")
		}
		productionOK(t, order6(i, "a", 2, "1", "deployBattle", "1"))
		productionOK(t, order6(i, "a", 3, "1", "confirmBattle"))
		productionOK(t, order6(i, "b", 1, "1", "abandonBattle"))
		check("protected")
		own, _ := i.View("b", "b")
		if own.Fields["base_hp"] != 9 {
			t.Fatal(own)
		}
		out := make(chan instance.Delivery, 128)
		_, e := i.Reconnect("g", "a")
		productionOK(t, e)
		i.EnableViews("a", "g", func(d instance.Delivery) { out <- d })
		synctest.Wait()
		replay := false
		for len(out) > 0 {
			d := <-out
			body := string(d.Payload)
			if d.Topic == "privateStateUpdate" {
				var v instance.View
				productionOK(t, json.Unmarshal(d.Payload, &v))
				delete(v.Fields, "base_hp")
				delete(v.Fields, "base_max_hp")
				delete(v.Fields, "base_defense")
				b, _ := json.Marshal(v.Fields)
				body = string(b)
			}
			if strings.Contains(body, "base_hp") || strings.Contains(body, "base_max_hp") || strings.Contains(body, "base_defense") || strings.Contains(body, "damage") {
				t.Fatal(body)
			}
			if d.Topic == "mapSnapshot" && strings.Contains(body, "protected") {
				replay = true
			}
		}
		if !replay {
			t.Fatal("missing protected map")
		}
		time.Sleep(60*time.Second - time.Millisecond)
		synctest.Wait()
		if attack6C(i, "c", "b", 1) == nil {
			t.Fatal("early attack")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		check("normal")
		productionOK(t, i.ApplyResources("c", economy.Change{Resource: economy.Food, Delta: 200}))
		productionOK(t, attack6C(i, "c", "b", 1))
	})
}

func TestPhase6CMutual(t *testing.T) {
	i := gameplayMatch(t, "a", "b")
	scoutBase6C(t, i, "a", "b")
	scoutBase6C(t, i, "b", "a")
	for _, u := range []string{"a", "b"} {
		_, e := i.AddCharacter(u, character.Military, 1)
		productionOK(t, e)
	}
	productionOK(t, attack6C(i, "a", "b", 1))
	productionOK(t, attack6C(i, "b", "a", 1))
	productionOK(t, order6(i, "a", 2, "1", "deployBattle", "1"))
	if order6(i, "a", 3, "2", "deployBattle", "1") == nil {
		t.Fatal("double dispatch")
	}
	productionOK(t, order6(i, "a", 3, "2", "deployBattle", "4"))
}
