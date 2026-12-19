package chat

import (
	"context"
	"encoding/json"
	"slices"

	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type presence struct {
	User       string `json:"user_id"`
	Status     string `json:"status"`
	Room       string `json:"room_id"`
	Connection string `json:"connection_status"`
}

func (p *presence) read(value any, user string) bool {
	raw, ok := value.(string)
	if !ok || json.Unmarshal([]byte(raw), p) != nil || (p.User != "" && p.User != user) || p.Connection == "disconnected" {
		return false
	}
	switch p.Status {
	case "in_lobby":
		return p.Room == ""
	case "in_room", "in_game":
		return p.Room != ""
	default:
		return false
	}
}

func privateChat(ctx context.Context, db *redis.Client, manager *connection.ConnectionManager, sender *connection.Session, msg protocol.PrivateChatMessage) error {
	if msg.Type != "text" && msg.Type != "emoji" {
		return protocol.ErrInvalidMessage
	}
	if db == nil || sender.ConnectionID == "" {
		return protocol.ErrForbidden
	}
	// Discover only the room key here. The MGET below authorizes the
	// operation from a single snapshot, including the sender's status.
	senderKey := "user_status:" + sender.UserID
	hint, err := db.Get(ctx, senderKey).Result()
	if err == redis.Nil {
		return protocol.ErrForbidden
	}
	if err != nil {
		return err
	}
	var initial presence
	if !initial.read(hint, sender.UserID) {
		return protocol.ErrForbidden
	}
	keys := []string{"session_account:" + sender.UserID, senderKey, "user_status:" + msg.To, "session_account:" + msg.To}
	if initial.Status == "in_game" {
		keys = append(keys, "room:"+initial.Room)
	}
	values, err := db.MGet(ctx, keys...).Result()
	if err != nil {
		return err
	}
	current, ok := manager.Get(sender.UserID)
	if !ok || current != sender || values[0] != "session:"+sender.ConnectionID || values[1] != hint {
		return protocol.ErrForbidden
	}
	var target presence
	if !target.read(values[2], msg.To) {
		return protocol.ErrForbidden
	}

	if initial.Status != "in_game" && target.Status != "in_game" {
		session, ok := manager.Get(msg.To)
		if !ok {
			return protocol.ErrNotFound
		}
		if values[3] != "session:"+session.ConnectionID {
			return protocol.ErrForbidden
		}
		body, err := protocol.CapsulateChatMessage(uuid.NewString(), sender.UserID, msg.To, msg.Type, msg.Content)
		if err != nil {
			return err
		}
		return session.WriteMessage(body)
	}
	if initial.Status != "in_game" || target.Status != "in_game" || initial.Room != target.Room ||
		manager.ContactChat == nil || msg.To == sender.UserID {
		return protocol.ErrForbidden
	}
	var room struct {
		ID       string   `json:"roomId"`
		Status   string   `json:"status"`
		Instance string   `json:"gameInstanceId"`
		Users    []string `json:"userIds"`
		Offline  []string `json:"disconnectedUserIds"`
	}
	raw, ok := values[4].(string)
	if !ok || json.Unmarshal([]byte(raw), &room) != nil || room.ID != initial.Room || room.Status != "in_game" ||
		!sender.Joined(room.Instance) {
		return protocol.ErrForbidden
	}
	for _, user := range []string{sender.UserID, msg.To} {
		if !slices.Contains(room.Users, user) || slices.Contains(room.Offline, user) {
			return protocol.ErrForbidden
		}
	}
	return manager.ContactChat(ctx, sender, room.Instance, msg)
}
