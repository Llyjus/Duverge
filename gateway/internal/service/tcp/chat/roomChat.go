package chat

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/redis/go-redis/v9"

	connection "gateway/internal/service/tcp/connection"
	protocol "gateway/internal/service/tcp/protocol"

	"github.com/google/uuid"
)

// roomChat sends a chat message to all members of a room.
func roomChat(
	redisClient *redis.Client,
	manager *connection.ConnectionManager,
	ctx context.Context,
	roomID string,
	sender *connection.Session,
	message_type string,
	content string,
) error {

	// Authorize and select recipients from one Redis snapshot.
	userID := sender.UserID
	values, err := redisClient.MGet(ctx, "room:"+roomID, "session_account:"+userID, "user_status:"+userID).Result()
	if err != nil {
		return err
	}
	raw, ok := values[0].(string)
	statusJSON, hasStatus := values[2].(string)
	if !ok || !hasStatus || sender.ConnectionID == "" || values[1] != "session:"+sender.ConnectionID {
		return protocol.ErrForbidden
	}
	var room struct {
		Status  string
		ID      string   `json:"roomId"`
		Members []string `json:"userIds"`
		Offline []string `json:"disconnectedUserIds"`
	}
	var status struct {
		Status     string
		Room       string `json:"room_id"`
		Connection string `json:"connection_status"`
	}
	if json.Unmarshal([]byte(raw), &room) != nil || json.Unmarshal([]byte(statusJSON), &status) != nil ||
		room.Status == "in_game" || status.Status == "in_game" || room.ID != roomID || status.Room != roomID || status.Connection == "disconnected" ||
		!slices.Contains(room.Members, userID) || slices.Contains(room.Offline, userID) {
		return protocol.ErrForbidden
	}

	for _, memberID := range room.Members {
		if slices.Contains(room.Offline, memberID) {
			continue
		}
		session, ok := manager.Get(memberID)
		if !ok {
			continue
		}

		messageID := uuid.NewString()

		chatPostBytes, err := protocol.CapsulateChatMessage(
			messageID,
			userID,
			memberID,
			message_type,
			content,
		)
		if err != nil {
			return err
		}

		err = session.WriteMessage(chatPostBytes)
		if err != nil {
			return err
		}
	}
	return nil
}
