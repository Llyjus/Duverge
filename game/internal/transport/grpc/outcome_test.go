package grpc

import (
	"encoding/json"
	"game/internal/instance"
	pb "game/proto/gateway/gen"
	"testing"
)

func TestSettlementBeforeRoomAck(t *testing.T) {
	h := NewCompletionStreams()
	count := 0
	result := instance.Settlement{ID: "game-completion:i", Mode: "duo", Winner: 1}
	for j, u := range []string{"a", "b", "c", "d"} {
		result.Players[j].User = u
	}
	raw, _ := json.Marshal(result)
	for _, id := range []string{"g1", "g2"} {
		var stream *GatewayStream
		var e error
		stream, e = h.Register(id, func(msg *pb.GameMessage) error {
			if b := msg.GetBroadcast(); b != nil {
				if b.Topic != "gameSettlement" || len(b.TargetUserIds) != 4 || string(b.Payload) != string(raw) {
					t.Fatal(b)
				}
				count++
			} else {
				if count != 2 {
					t.Fatal("premature room reset")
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
