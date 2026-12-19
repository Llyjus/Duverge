package grpc

import (
	"context"
	"fmt"
	"game/internal/character"
	"game/internal/instance"
	"game/internal/tile"
	pb "game/proto/gateway/gen"
	"testing"
	"testing/synctest"
	"time"
)

// Run the actual GatewayMessage dispatch path with a shared scouted site.
func TestPhase6BStream(t *testing.T) {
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
			if _, err := i.AddCharacter(u, character.Production, 1); err != nil {
				t.Fatal(err)
			}
		}
		var p tile.Position
		a, _ := i.BasePosition("a")
		b, _ := i.BasePosition("b")
		v, _ := i.MapView("a")
		for _, x := range v.Tiles {
			if x.InfiniteCrop {
				p = tile.Position{X: a.X + x.X, Y: a.Y + x.Y}
				break
			}
		}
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
		if e := i.AssignProducer("a", "a:1", p); e != nil {
			t.Fatal(e)
		}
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
		for _, kind := range []string{"assignProduction", "contestResource"} {
			response = nil
			action := &pb.PlayerAction{UserId: "b", InstanceId: "i", Sequence: 1, ActionType: kind, Payload: fmt.Appendf(nil, `{"x":%d,"y":%d,"character_id":"1","tile_revision":2}`, p.X-b.X, p.Y-b.Y)}
			if e := h.player(s, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerAction{PlayerAction: action}}); e != nil {
				t.Fatal(e)
			}
			if response == nil || response.Accepted != (kind == "contestResource") {
				t.Fatal(kind, response)
			}
		}
		for _, u := range []string{"a", "b"} {
			v, _ := i.View(u, u)
			if v.Fields["battles"] == nil {
				t.Fatal(u)
			}
		}
	})
}
