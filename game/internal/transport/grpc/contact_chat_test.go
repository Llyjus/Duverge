package grpc

import (
	"context"
	"encoding/json"
	"game/internal/instance"
	pb "game/proto/gateway/gen"
	"testing"
)

func TestContactChatStreams(t *testing.T) {
	m := instance.NewManager()
	defer m.StopAll(context.Background())
	i, e := m.CreateMatch("i", "r", "solo", []string{"a", "b"})
	if e != nil {
		t.Fatal(e)
	}
	h := NewGameHandler(nil, nil, m)
	var messages []*pb.Broadcast
	accepted := false
	sender, e := h.completions.Register("first", func(msg *pb.GameMessage) error {
		if msg.GetActionResponse() == nil {
			t.Fatal("public leak")
		}
		accepted = msg.GetActionResponse().Accepted
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	_, e = h.completions.Register("second", func(msg *pb.GameMessage) error {
		messages = append(messages, msg.GetBroadcast())
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = i.Join("first", "r", "a"); e != nil {
		t.Fatal(e)
	}
	if _, e = i.Join("second", "r", "b"); e != nil {
		t.Fatal(e)
	}
	send := func(payload string, want bool) {
		t.Helper()
		accepted = !want
		a := &pb.PlayerAction{InstanceId: "i", UserId: "a", ActionType: "contactChat", Payload: []byte(payload)}
		if err := h.player(sender, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerAction{PlayerAction: a}}); err != nil || accepted != want {
			t.Fatal(err, accepted)
		}
	}
	const msg = `{"to":"b","type":"text","content":"hello"}`
	send(msg, false)
	p, _ := i.BasePosition("a")
	if e = i.EstablishContact("a", "b", p); e != nil {
		t.Fatal(e)
	}
	send(`{"from":"c","to":"b","type":"text","content":"hello"}`, false)
	send(msg, true)
	if len(messages) != 1 {
		t.Fatal(len(messages))
	}
	b := messages[0]
	var body map[string]string
	if b.Topic != "contactChat" || len(b.TargetUserIds) != 1 || b.TargetUserIds[0] != "b" || json.Unmarshal(b.Payload, &body) != nil || body["from"] != "a" || body["content"] != "hello" {
		t.Fatal(b)
	}
	if _, e = i.Move("first", "a", 1, "move", []byte(`{"dx":1}`)); e != nil {
		t.Fatal(e)
	}
}
