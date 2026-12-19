package grpc

import (
	"encoding/json"
	"game/internal/instance"
	pb "game/proto/gateway/gen"
	"slices"
	"testing"
)

func TestSettlementBeforeRoomAck(t *testing.T) {
	for _, tc := range []struct {
		mode string
		n    int
	}{{"duo", 4}, {"solo", 2}, {"solo", 3}, {"solo", 4}} {
		users := []string{"a", "b", "c", "d"}[:tc.n]
		h := NewCompletionStreams()
		count := 0
		result := instance.Settlement{ID: "game-completion:i", Mode: tc.mode, Winner: 1}
		for _, u := range users {
			result.Players = append(result.Players, instance.Standing{User: u})
		}
		raw, _ := json.Marshal(result)
		for _, id := range []string{"g1", "g2"} {
			var stream *GatewayStream
			var e error
			stream, e = h.Register(id, func(msg *pb.GameMessage) error {
				if b := msg.GetBroadcast(); b != nil {
					if b.Topic != "gameSettlement" || !slices.Equal(b.TargetUserIds, users) || string(b.Payload) != string(raw) {
						t.Fatal(b)
					}
					count++
				} else {
					if count != 2 {
						t.Fatal("premature room reset")
					}
					if string(msg.GetGameCompleted().GetSettlement()) != string(raw) {
						t.Fatal("completion lost settlement")
					}
					h.Acknowledge(stream, &pb.GameCompletionAck{CompletionId: result.ID, Handled: true, RoomUpdated: true})
				}
				return nil
			})
			if e != nil {
				t.Fatal(e)
			}
		}
		ok, e := h.NotifyGameCompleted(t.Context(), instance.Completion{CompletionID: result.ID, InstanceID: "i", RoomID: "r", Settlement: string(raw)})
		if !ok || e != nil {
			t.Fatal(ok, e)
		}
	}
}

func TestShortSoloControl(t *testing.T) {
	for _, users := range [][]string{{"a", "b"}, {"a", "b", "c"}} {
		h := NewGameHandler(nil, nil)
		defer h.instances.StopAll(t.Context())
		c := &pb.GameControl{InstanceId: "match", RoomId: "room", Action: pb.ControlAction_CONTROL_ACTION_START, GameMode: "duo", UserIds: users}
		if h.control(c).State != instance.StateFailed {
			t.Fatal("short duo")
		}
		c.GameMode = "solo"
		for range 2 {
			if s := h.control(c); s.State != instance.StateRunning {
				t.Fatal(s)
			}
		}
		c.RoomType = "ranked"
		if h.control(c).State != instance.StateFailed {
			t.Fatal("changed room type on retry")
		}
		c.RoomType = ""
		c.UserIds[0], c.UserIds[1] = c.UserIds[1], c.UserIds[0]
		if h.control(c).State != instance.StateFailed {
			t.Fatal("changed seats on retry")
		}
	}
}
