package grpc

import (
	"context"
	"game/internal/character"
	"game/internal/instance"
	pb "game/proto/gateway/gen"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestPhase6AStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		h := NewGameHandler(nil, nil, m)
		i, e := m.CreateInstanceForRoom("i", "r")
		if e != nil {
			t.Fatal(e)
		}
		out := make(chan *pb.GameMessage, 80)
		s, e := h.completions.Register("g", func(msg *pb.GameMessage) error { out <- msg; return nil })
		if e != nil {
			t.Fatal(e)
		}
		defer h.completions.Unregister(s)
		for _, u := range []string{"a", "b"} {
			if e := h.player(s, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerJoin{PlayerJoin: &pb.PlayerJoin{UserId: u, RoomId: "r", InstanceId: "i"}}}); e != nil {
				t.Fatal(e)
			}
			if _, err := i.AddCharacter(u, character.Military, 1); err != nil {
				t.Fatal(err)
			}
		}
		if _, e := i.StartBattle("contest", "a", "b", 0); e != nil {
			t.Fatal(e)
		}
		synctest.Wait()
		for len(out) > 0 {
			<-out
		}
		act := func(u, k string, seq uint64, payload string) {
			e := h.player(s, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerAction{PlayerAction: &pb.PlayerAction{UserId: u, InstanceId: "i", Sequence: seq, ActionType: k, Payload: []byte(payload)}}})
			if e != nil {
				t.Fatal(e)
			}
			synctest.Wait()
			accepted, found := false, false
			for len(out) > 0 {
				msg := <-out
				if a := msg.GetActionResponse(); a != nil {
					accepted = a.Accepted
				}
				b := msg.GetBroadcast()
				if b != nil && strings.Contains(string(b.Payload), `"character_ids":["1"]`) {
					if b.Topic != "privateStateUpdate" || b.ToAllPlayers || len(b.TargetUserIds) != 1 || b.TargetUserIds[0] != "a" {
						t.Fatal("deployment leak")
					}
					found = true
				}
			}
			if !accepted || k == "deployBattle" && !found {
				t.Fatal(k)
			}
		}
		act("a", "deployBattle", 1, `{"battle_id":"1","character_ids":["1"]}`)
		act("a", "confirmBattle", 2, `{"battle_id":"1"}`)
		act("b", "abandonBattle", 1, `{"battle_id":"1"}`)
		if r, ok := i.BattleResult("1"); !ok || r.Winner != "a" || r.Losses != [2]int{1, 0} {
			t.Fatal(r)
		}
	})
}
