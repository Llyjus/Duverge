package game

import (
	"context"
	"encoding/json"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	pb "gateway/proto/game/gen"
	"github.com/google/uuid"
)

func validContact(msg protocol.PrivateChatMessage) bool {
	return msg.To != "" && (msg.Type == "text" || msg.Type == "emoji") && len(msg.Content) > 0 && len(msg.Content) <= 8192
}

func bindContactChat(manager *connection.ConnectionManager, client *gameclient.Client) {
	manager.ContactChat = func(ctx context.Context, s *connection.Session, instance string, msg protocol.PrivateChatMessage) error {
		if !validContact(msg) {
			return protocol.ErrInvalidMessage
		}
		payload, err := json.Marshal(msg)
		if err != nil || len(payload) > 60<<10 {
			return protocol.ErrInvalidMessage
		}
		action := &pb.PlayerAction{UserId: s.UserID, InstanceId: instance, ActionType: "contactChat", Payload: payload}
		// Cancellation can race with the stream callback. Never block its reader.
		accepted := make(chan bool, 1)
		if err := client.Player(ctx, nil, action, func(reply *pb.GameMessage) {
			accepted <- reply.GetActionResponse().GetAccepted()
		}); err != nil {
			return err
		}
		select {
		case ok := <-accepted:
			if !ok {
				return protocol.ErrForbidden
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func deliverContactChat(manager *connection.ConnectionManager, b *pb.Broadcast) {
	var msg struct {
		From string `json:"from"`
		protocol.PrivateChatMessage
	}
	if b.ToAllPlayers || len(b.TargetUserIds) != 1 || json.Unmarshal(b.Payload, &msg) != nil ||
		!validContact(msg.PrivateChatMessage) || msg.From == "" || msg.From == msg.To || b.TargetUserIds[0] != msg.To {
		return
	}
	s, ok := manager.Get(msg.To)
	if !ok {
		return
	}
	body, err := protocol.CapsulateChatMessage(uuid.NewString(), msg.From, msg.To, msg.Type, msg.Content)
	if err == nil {
		s.QueueContactChat(body, b.InstanceId)
	}
}
