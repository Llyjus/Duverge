package instance_test

import (
	"encoding/json"
	"game/internal/instance"
	"reflect"
	"testing"
	"testing/synctest"
)

func TestContactDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		ch := make(chan instance.Delivery, 256)
		send := func(d instance.Delivery) { ch <- d }
		for _, u := range []string{"a", "b", "c", "d"} {
			i.EnableViews(u, "g", send)
		}
		synctest.Wait()
		pos, _ := i.BasePosition("c")
		productionOK(t, i.EstablishContact("a", "c", pos))
		check := func(want map[string]string) {
			t.Helper()
			synctest.Wait()
			for len(ch) > 0 {
				d := <-ch
				if d.Topic != "contactUpdate" {
					continue
				}
				other, ok := want[d.Viewer]
				if !ok {
					t.Fatal("unexpected recipient", d.Viewer)
				}
				delete(want, d.Viewer)
				var msg struct {
					Viewer   string `json:"viewer_id"`
					Revision uint64
					Contacts []map[string]any
				}
				productionOK(t, json.Unmarshal(d.Payload, &msg))
				if msg.Viewer != d.Viewer || msg.Revision == 0 || len(msg.Contacts) != 1 {
					t.Fatal(msg)
				}
				c := msg.Contacts[0]
				base, _ := i.BasePosition(d.Viewer)
				if c["user_id"] != other || c["cause"] != "ability" || c["x"] != float64(pos.X-base.X) || c["y"] != float64(pos.Y-base.Y) || c["discovered_by_me"] != (d.Viewer == "a") || c["teammate"] != false || c["at_unix_ms"] == nil {
					t.Fatal(c)
				}
				v, _ := i.View(d.Viewer, d.Viewer)
				data, _ := json.Marshal(v.Fields["contacts"])
				listed, _ := json.Marshal(msg.Contacts)
				var a, b any
				productionOK(t, json.Unmarshal(data, &a))
				productionOK(t, json.Unmarshal(listed, &b))
				if !reflect.DeepEqual(a, b) {
					t.Fatal(a, b)
				}
			}
			if len(want) != 0 {
				t.Fatal("missing", want)
			}
		}
		check(map[string]string{"a": "c", "c": "a"})
		v, _ := i.View("b", "a")
		if _, ok := v.Fields["contacts"]; ok {
			t.Fatal("leaked contacts")
		}
		productionOK(t, i.EstablishContact("c", "a", pos))
		check(nil)
		_, err := i.Reconnect("g", "a")
		productionOK(t, err)
		i.EnableViews("a", "g", send)
		check(map[string]string{"a": "c"})
	})
}
