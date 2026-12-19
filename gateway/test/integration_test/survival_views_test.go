package integrationtest

import (
	"bytes"
	"fmt"
	"testing"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	pb "gateway/proto/game/gen"
)

func TestPhase4DSurvivalRouting(t *testing.T) {
	testPersonalRouting(t, "survivalUpdate")
}

func TestPhase5CProductionRouting(t *testing.T) {
	testPersonalRouting(t, "productionUpdate")
}

func TestPhase7B3ContactRouting(t *testing.T) {
	testPersonalRouting(t, "contactUpdate")
}

func TestTradeRouting(t *testing.T) {
	for _, topic := range []string{"tradeUpdate", "tradeResult"} {
		t.Run(topic, func(t *testing.T) { testPersonalRouting(t, topic) })
	}
}

func testPersonalRouting(t *testing.T, topic string) {
	m := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(m, nil, c)
	a := openViewSocket(t, m, "a", true)
	b := openViewSocket(t, m, "b", true)
	legacy := openViewSocket(t, m, "legacy", false)
	update := func(user string, rev int) *pb.Broadcast {
		extra := ""
		switch topic {
		case "tradeUpdate":
			extra = `,"offers":[]`
		case "tradeResult":
			extra = `,"results":[{"id":"1"}]`
		case "contactUpdate":
			extra = `,"contacts":[{"user_id":"c","cause":"ability","discovered_by_me":true,"teammate":false,"x":0,"y":-1,"at_unix_ms":12}]`
		}
		return &pb.Broadcast{InstanceId: "m", Topic: topic, TargetUserIds: []string{user}, Payload: []byte(fmt.Sprintf(`{"viewer_id":%q,"revision":%d%s}`, user, rev, extra))}
	}
	if topic == "contactUpdate" || topic == "tradeUpdate" || topic == "tradeResult" {
		c.OnBroadcast(update("a", 10))
		a.empty(t)
		a.session.AuthStatus = true
		b.session.AuthStatus = true
		legacy.session.AuthStatus = true
		for _, extra := range []string{`,"target_id":""`, `,"target_id":null`, `,"view":{}`} {
			msg := update("a", 10)
			msg.Payload = append(msg.Payload[:len(msg.Payload)-1], extra+"}"...)
			c.OnBroadcast(msg)
		}
		prod := update("a", 3)
		prod.Topic = "productionUpdate"
		prod.Payload = []byte(`{"viewer_id":"a","revision":3}`)
		c.OnBroadcast(prod)
		if !bytes.Contains(a.read(t), []byte("productionUpdate")) {
			t.Fatal("missing production")
		}
	}
	for _, users := range [][]string{nil, {"b"}, {"a", "b"}} {
		msg := update("a", 10)
		msg.TargetUserIds = users
		c.OnBroadcast(msg)
	}
	mixed := update("a", 10)
	mixed.ToAllPlayers = true
	c.OnBroadcast(mixed)
	wrong := update("a", 10)
	wrong.InstanceId = "other"
	c.OnBroadcast(wrong)
	foreign := update("a", 10)
	foreign.Payload = []byte(`{"viewer_id":"a","revision":10,"target_id":"b"}`)
	c.OnBroadcast(foreign)
	c.OnBroadcast(update("legacy", 1))
	c.OnBroadcast(update("a", 0))
	a.empty(t)
	b.empty(t)
	legacy.empty(t)
	scout := update("a", 3)
	scout.Topic = "explorationUpdate"
	scout.Payload = []byte(`{"viewer_id":"a","revision":3,"mode":"random"}`)
	c.OnBroadcast(scout)
	for _, rev := range []int{3, 3, 2, 4} {
		c.OnBroadcast(update("a", rev))
	}
	for _, want := range []string{"explorationUpdate", `"revision":3`, `"revision":4`} {
		if got := a.read(t); !bytes.Contains(got, []byte(want)) {
			t.Fatalf("expected %s, got %s", want, got)
		}
	}
	a.empty(t)
	b.empty(t)
	a.session.QueueJoin([]byte("resume"), "m", true)
	c.OnBroadcast(update("a", 4))
	if string(a.read(t)) != "resume" || !bytes.Contains(a.read(t), []byte(topic)) {
		t.Fatal("missing reconnect snapshot")
	}
	a.session.QueueJoin([]byte("legacy"), "m", false)
	c.OnBroadcast(update("a", 5))
	if string(a.read(t)) != "legacy" {
		t.Fatal("join")
	}
	a.empty(t)
}

func TestTradeIndependentRevisions(t *testing.T) {
	m := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(m, nil, c)
	a := openViewSocket(t, m, "a", true)
	a.session.AuthStatus = true
	for _, tc := range []struct{ topic, field string }{{"tradeUpdate", "offers"}, {"tradeResult", "results"}} {
		c.OnBroadcast(&pb.Broadcast{InstanceId: "m", Topic: tc.topic, TargetUserIds: []string{"a"}, Payload: []byte(fmt.Sprintf(`{"viewer_id":"a","revision":1,"%s":[{"id":"1"}]}`, tc.field))})
		if !bytes.Contains(a.read(t), []byte(tc.topic)) {
			t.Fatal(tc.topic)
		}
	}
}
