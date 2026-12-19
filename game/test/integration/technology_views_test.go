package instance_test

import (
	"encoding/json"
	"game/internal/economy"
	"game/internal/instance"
	"game/internal/technology"
	"game/internal/visibility"
	"testing"
	"testing/synctest"
)

func TestTechnologyViewPermissions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		productionOK(t, i.GrantCatalyst("b", "private-item", "terrain"))
		productionOK(t, i.ApplyResources("b", economy.Change{Resource: economy.OriginOre, Delta: 30}))
		_, e := i.UpgradeTechnology("g", "b", 1, 1, "")
		productionOK(t, e)
		scoutBase6C(t, i, "a", "b")
		v, _ := i.View("a", "b")
		if v.Fields["technology"] != nil {
			t.Fatal("map contact shared tech")
		}
		g := grant3b(visibility.Technology)
		productionOK(t, i.Grant(g))
		v, _ = i.View("a", "b")
		tech := v.Fields["technology"].(map[string]int)
		if len(tech) != 1 || tech["level"] != 1 {
			t.Fatal(tech)
		}
		productionOK(t, i.Revoke("a", "b", g.Source))
		v, _ = i.View("a", "b")
		if v.Fields["technology"] != nil {
			t.Fatal("expired permission")
		}
		destroy6D(t, i, "c", "a", 1, 1, "1")
		_, e = i.Spectate("g", "a", 2, "spectate", []byte(`{"target_id":"b"}`))
		productionOK(t, e)
		out := make(chan instance.Delivery, 32)
		i.EnableViews("a", "g", func(d instance.Delivery) { out <- d })
		synctest.Wait()
		for len(out) > 0 {
			d := <-out
			if d.Topic != "spectatorUpdate" {
				continue
			}
			var data struct {
				View struct {
					Technology technology.State `json:"technology"`
				} `json:"view"`
			}
			productionOK(t, json.Unmarshal(d.Payload, &data))
			s := data.View.Technology
			if s.Level != 1 || len(s.History) != 1 || s.Catalysts["private-item"] != "terrain" {
				t.Fatal(s)
			}
			return
		}
		t.Fatal("missing spectator snapshot")
	})
}
