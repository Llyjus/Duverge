package instance_test

import (
	"encoding/json"
	"game/internal/economy"
	"game/internal/instance"
	"game/internal/player"
	"testing"
	"testing/synctest"
)

func destroy6D(t *testing.T, i *instance.GameInstance, killer, victim string, seq, defSeq uint64, role string) {
	t.Helper()
	scoutBase6C(t, i, killer, victim)
	productionOK(t, i.SetCharacterModifier(killer, killer+":"+role, 14000))
	id, e := i.StartBattle("siege", killer, victim, 0)
	productionOK(t, e)
	productionOK(t, order6(i, killer, seq, id, "deployBattle", role))
	productionOK(t, order6(i, killer, seq+1, id, "confirmBattle"))
	productionOK(t, order6(i, victim, defSeq, id, "abandonBattle"))
	s, _ := i.Gameplay(victim)
	if s.Status() != player.Eliminated || len(s.Roster()) != 0 {
		t.Fatal("surviving defender")
	}
}
func TestSpectating(t *testing.T) {
	for _, mode := range []string{"solo", "duo"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				i := match6D(t, mode)
				watch := func(n uint64, u string) error {
					_, e := i.Spectate("g", "a", n, "spectate", []byte(`{"target_id":"`+u+`"}`))
					return e
				}
				if watch(1, "b") == nil {
					t.Fatal("active spectator")
				}
				destroy6D(t, i, "c", "a", 1, 1, "1")
				if watch(2, "a") == nil || watch(2, "outside") == nil {
					t.Fatal("invalid viewer")
				}
				if mode == "duo" && watch(2, "c") == nil {
					t.Fatal("enemy spectator")
				}
				out := make(chan instance.Delivery, 100)
				enable := func() { i.EnableViews("a", "g", func(d instance.Delivery) { out <- d }) }
				enable()
				check := func(want string) {
					t.Helper()
					synctest.Wait()
					var last map[string]any
					for len(out) > 0 {
						d := <-out
						if d.Topic == "spectatorUpdate" {
							if d.Viewer != "a" {
								t.Fatal(d.Viewer)
							}
							last = nil
							productionOK(t, json.Unmarshal(d.Payload, &last))
						}
					}
					if last["watching_id"] != want {
						t.Fatal("target mismatch", last["watching_id"], want)
					}
					if want == "" {
						if last["view"] != nil {
							t.Fatal("stale data")
						}
						return
					}
					view := last["view"].(map[string]any)
					for _, k := range []string{"base_hp", "characters", "recruitment", "resources", "population", "power"} {
						if view[k] == nil {
							t.Fatal(k)
						}
					}
					for _, k := range []string{"map", "production", "survival", "exploration"} {
						if last[k] == nil {
							t.Fatal(k)
						}
					}
				}
				productionOK(t, watch(2, "b"))
				check("b")
				productionOK(t, i.ApplyResources("b", economy.Change{Resource: economy.Food, Delta: 10}))
				check("b")
				_, e := i.Reconnect("g", "a")
				productionOK(t, e)
				enable()
				check("b")
				n := uint64(3)
				if mode == "solo" {
					productionOK(t, watch(n, "c"))
					check("c")
					n++
				}
				_, e = i.Spectate("g", "a", n, "stopSpectating", []byte("{}"))
				productionOK(t, e)
				check("")
			})
		})
	}
}
