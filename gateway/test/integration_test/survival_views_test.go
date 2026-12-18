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

func testPersonalRouting(t *testing.T, topic string) {
	m := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(m, nil, c)
	a := openViewSocket(t, m, "a", true)
	b := openViewSocket(t, m, "b", true)
	legacy := openViewSocket(t, m, "legacy", false)
	update := func(user string, rev int) *pb.Broadcast {
		return &pb.Broadcast{InstanceId: "m", Topic: topic, TargetUserIds: []string{user}, Payload: []byte(fmt.Sprintf(`{"viewer_id":%q,"revision":%d}`, user, rev))}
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
