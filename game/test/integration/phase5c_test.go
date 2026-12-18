package instance_test

import (
	"encoding/json"
	"fmt"
	"game/internal/economy"
	"game/internal/instance"
	"testing"
	"testing/synctest"
	"time"
)

func TestPhase5CPrivateStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b")
		farm, _ := productionSites(t, i)
		base, _ := i.BasePosition("a")
		data := fmt.Appendf(nil, `{"character_id":"2","x":%d,"y":%d}`, farm.X-base.X, farm.Y-base.Y)
		var frames []instance.Delivery
		send := func(d instance.Delivery) {
			if d.Topic == "productionUpdate" {
				frames = append(frames, d)
			}
		}
		for _, u := range []string{"a", "b"} {
			i.EnableViews(u, "g", send)
		}
		synctest.Wait()
		if len(frames) != 2 {
			t.Fatal(len(frames))
		}
		frames = nil
		_, e := i.ProductionAction("g", "a", 1, "assignProduction", data)
		productionOK(t, e)
		verify := func(remaining int64) {
			synctest.Wait()
			if len(frames) != 1 || frames[0].Viewer != "a" {
				t.Fatal(len(frames))
			}
			var state struct {
				Workers []struct {
					Eligible   bool
					Resource   string
					Efficiency int
				}
				Production struct {
					Remaining int64 `json:"remaining_ms"`
				}
			}
			productionOK(t, json.Unmarshal(frames[0].Payload, &state))
			if len(state.Workers) != 1 || !state.Workers[0].Eligible || state.Workers[0].Resource != "food" || state.Workers[0].Efficiency != 100 || state.Production.Remaining != remaining {
				t.Fatal(state)
			}
			frames = nil
		}
		verify(10000)
		time.Sleep(time.Second)
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 1}))
		synctest.Wait()
		if len(frames) != 0 {
			t.Fatal("unrelated revision sent a countdown")
		}
		_, e = i.Reconnect("g", "a")
		productionOK(t, e)
		i.EnableViews("a", "g", send)
		verify(9000)
	})
}
