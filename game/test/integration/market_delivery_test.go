package instance_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"game/internal/economy"
	"game/internal/instance"
	"game/internal/trade"
)

type marketEnvelope struct {
	Viewer   string `json:"viewer_id"`
	Revision uint64
	Offers   []json.RawMessage
	Results  []trade.Result
}

func watchMarket(t *testing.T, i *instance.GameInstance) (func(instance.Delivery), func() (map[string]marketEnvelope, map[string]marketEnvelope)) {
	t.Helper()
	ch := make(chan instance.Delivery, 128)
	send := func(d instance.Delivery) {
		if d.Topic == "tradeUpdate" || d.Topic == "tradeResult" {
			ch <- d
		}
	}
	for _, u := range []string{"a", "b", "c", "d"} {
		i.EnableViews(u, "g", send)
	}
	drain := func() (map[string]marketEnvelope, map[string]marketEnvelope) {
		t.Helper()
		synctest.Wait()
		updates, results := map[string]marketEnvelope{}, map[string]marketEnvelope{}
		for len(ch) > 0 {
			d := <-ch
			var msg marketEnvelope
			productionOK(t, json.Unmarshal(d.Payload, &msg))
			if msg.Viewer != d.Viewer || msg.Revision == 0 {
				t.Fatal(d.Viewer, string(d.Payload))
			}
			if d.Topic == "tradeUpdate" {
				updates[d.Viewer] = msg
			} else {
				results[d.Viewer] = msg
			}
		}
		return updates, results
	}
	drain()
	return send, drain
}

func TestDirectedTradeDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		p, _ := i.BasePosition("c")
		productionOK(t, i.EstablishContact("a", "c", p))
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 2}))
		productionOK(t, i.ApplyResources("c", economy.Change{Resource: economy.CrystalOre, Delta: 3}))
		send, drain := watchMarket(t, i)
		create := trade.Action{Target: "c", Give: trade.Bundle{Resources: economy.Inventory{0, 2}}, Want: trade.Bundle{Resources: economy.Inventory{0, 0, 3}}}
		_, err := i.TradeAction("g", "a", 1, "tradeCreate", create)
		productionOK(t, err)
		updates, results := drain()
		if len(updates) != 2 || len(results) != 0 {
			t.Fatal("unexpected trade recipients", updates, results)
		}
		for _, u := range []string{"a", "c"} {
			offers := updates[u].Offers
			if len(offers) != 1 {
				t.Fatal(u, offers)
			}
			var o struct {
				ID, Kind, Owner, Target string
				Give, Want              trade.Bundle
				Deadline                int64 `json:"deadline_unix_ms"`
			}
			productionOK(t, json.Unmarshal(offers[0], &o))
			if o.ID != "t1" || o.Kind != "directed" || o.Owner != "a" || o.Target != "c" || o.Give.Resources != create.Give.Resources || o.Want.Resources != create.Want.Resources || o.Deadline != time.Now().Add(10*time.Second).UnixMilli() {
				t.Fatal(u, string(offers[0]))
			}
		}
		_, err = i.TradeAction("g", "c", 1, "tradeAccept", trade.Action{ID: "t1"})
		productionOK(t, err)
		cleared, results := drain()
		checkResult := func(u string) {
			t.Helper()
			r := results[u].Results
			if len(r) != 1 || r[0].ID != "t1" || r[0].Status != "accepted" {
				t.Fatal(u, r)
			}
		}
		if len(cleared) != 2 || len(results) != 2 {
			t.Fatal("unexpected settlement recipients", cleared, results)
		}
		for _, u := range []string{"a", "c"} {
			if cleared[u].Revision <= updates[u].Revision || cleared[u].Offers == nil || len(cleared[u].Offers) != 0 {
				t.Fatal("missing empty offer list", u, cleared[u])
			}
			checkResult(u)
		}
		_, err = i.Reconnect("g", "a")
		productionOK(t, err)
		i.EnableViews("a", "g", send)
		_, results = drain()
		checkResult("a")
	})
}

func TestAuctionDeliveryPrivacy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		w, _ := i.Wallet("a")
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -w.Resources[0]}, economy.Change{Resource: economy.OriginOre, Delta: 2}))
		time.Sleep(10 * time.Second)
		_, drain := watchMarket(t, i)
		_, err := i.TradeAction("g", "a", 1, "auctionCreate", trade.Action{Give: trade.Bundle{Resources: economy.Inventory{0, 2}}})
		productionOK(t, err)
		check := func(price int64, leader string) {
			t.Helper()
			updates, _ := drain()
			for _, u := range []string{"a", "b", "c", "d"} {
				offers := updates[u].Offers
				if len(offers) != 1 {
					t.Fatal("missing auction", u)
				}
				raw := offers[0]
				if bytes.Contains(raw, []byte(`"a"`)) || bytes.Contains(raw, []byte(`"c"`)) {
					t.Fatal("auction identity exposed", u, string(raw))
				}
				var o struct {
					ID, Kind string
					Price    int64
					Leading  bool
				}
				productionOK(t, json.Unmarshal(raw, &o))
				if o.ID != "t1" || o.Kind != "auction" || o.Price != price || o.Leading != (leader == u) {
					t.Fatal(u, string(raw))
				}
			}
		}
		check(0, "")
		_, err = i.TradeAction("g", "c", 1, "auctionBid", trade.Action{ID: "t1", Price: 40})
		productionOK(t, err)
		check(40, "c")
	})
}
