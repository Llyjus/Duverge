package grpc

import (
	"context"
	"fmt"
	"game/internal/character"
	"game/internal/instance"
	pb "game/proto/gateway/gen"
	"testing"
	"testing/synctest"
	"time"
)

func TestPhase6CStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		h := NewGameHandler(nil, nil, m)
		i, e := m.CreateInstanceForRoom("i", "r")
		if e != nil {
			t.Fatal(e)
		}
		for _, u := range []string{"a", "b"} {
			if _, e = i.Join("g", "r", u); e != nil {
				t.Fatal(e)
			}
		}
		if _, err := i.AddCharacter("b", character.Military, 1); err != nil {
			t.Fatal(err)
		}
		p, _ := i.BasePosition("a")
		b, _ := i.BasePosition("b")
		var response *pb.ActionResponse
		s, e := h.completions.Register("g", func(msg *pb.GameMessage) error {
			if r := msg.GetActionResponse(); r != nil {
				response = r
			}
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
		defer h.completions.Unregister(s)
		attempt := func(want bool) {
			t.Helper()
			response = nil
			action := &pb.PlayerAction{UserId: "b", InstanceId: "i", Sequence: 1, ActionType: "attackBase", Payload: fmt.Appendf(nil, `{"x":%d,"y":%d}`, p.X-b.X, p.Y-b.Y)}
			if e := h.player(s, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerAction{PlayerAction: action}}); e != nil {
				t.Fatal(e)
			}
			if response == nil || response.Accepted != want {
				t.Fatal(response)
			}
		}
		attempt(false)
		if e := i.SetRiverCrossing("b", "bridge", true); e != nil {
			t.Fatal(e)
		}
		for !i.CanUseTile("b", p) {
			frontier := i.ExplorationFrontier("b")
			if len(frontier) == 0 {
				t.Fatal("no path")
			}
			best := frontier[0]
			for _, q := range frontier {
				if q.Distance(p) < best.Distance(p) {
					best = q
				}
			}
			if e := i.ScoutTile("b", best); e != nil {
				t.Fatal(e)
			}
		}
		attempt(true)
		attempt(false)
	})
}
