package grpc

import (
	"context"
	"game/internal/instance"
	"game/internal/visibility"
	pb "game/proto/gateway/gen"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestPhase3BPrivateRouting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		h := NewGameHandler(nil, nil, m)
		match, err := m.CreateInstanceForRoom("i", "r")
		if err != nil {
			t.Fatal(err)
		}
		sessions := map[string]*GatewayStream{}
		outputs := map[string]chan *pb.GameMessage{}
		for _, u := range []string{"a", "b"} {
			out := make(chan *pb.GameMessage, 32)
			s, err := h.completions.Register("gw"+u, func(msg *pb.GameMessage) error { out <- msg; return nil })
			if err != nil {
				t.Fatal(err)
			}
			defer h.completions.Unregister(s)
			sessions[u] = s
			outputs[u] = out
			if err = h.player(s, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerJoin{PlayerJoin: &pb.PlayerJoin{UserId: u, InstanceId: "i", RoomId: "r"}}}); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if !(<-out).GetJoinResponse().GetAccepted() {
				t.Fatal("join not first")
			}
		}
		check := func(user, topic, fragment string) {
			t.Helper()
			synctest.Wait()
			out := outputs[user]
			found := false
			for len(out) > 0 {
				msg := <-out
				b := msg.GetBroadcast()
				if b == nil {
					if a := msg.GetActionResponse(); a != nil && !a.Accepted {
						t.Fatal(a)
					}
					continue
				}
				if b.Topic == "gameStateUpdate" {
					if strings.Contains(string(b.Payload), "food") {
						t.Fatal("public leak")
					}
					continue
				}
				if b.ToAllPlayers || len(b.TargetUserIds) != 1 || b.TargetUserIds[0] != user || !strings.Contains(string(b.Payload), `"viewer_id":"`+user+`"`) {
					t.Fatal("misrouted", b)
				}
				if b.Topic == topic && strings.Contains(string(b.Payload), fragment) {
					found = true
				}
			}
			if !found {
				t.Fatal("missing", user, topic, fragment)
			}
		}
		check("a", "privateStateUpdate", `"food":150`)
		check("b", "playerViewUpdate", `"view":{}`)
		time.Sleep(30 * time.Second)
		check("a", "privateStateUpdate", `"balance":1`)
		check("b", "privateStateUpdate", `"balance":1`)
		if err = h.player(sessions["a"], &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerAction{PlayerAction: &pb.PlayerAction{UserId: "a", InstanceId: "i", Sequence: 1, ActionType: "recruit", Payload: []byte(`{"profession":"production","cost":1,"quantity":1}`)}}}); err != nil {
			t.Fatal(err)
		}
		check("a", "privateStateUpdate", `"total_spent":1`)
		g := visibility.Grant{Viewer: "b", Target: "a", Source: visibility.Source{Kind: visibility.System, ID: "share"}, Fields: visibility.Food, Expires: time.Now().Add(time.Second)}
		if err = match.Grant(g); err != nil {
			t.Fatal(err)
		}
		check("b", "playerViewUpdate", `"food":150`)
		time.Sleep(time.Second)
		check("b", "playerViewUpdate", `"view":{}`)
	})
}
