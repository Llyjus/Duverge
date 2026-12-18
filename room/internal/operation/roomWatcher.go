package operation

import (
	"context"
	"encoding/json"
	"errors"

	"room/internal/entity"
	"room/internal/message"

	redis "github.com/redis/go-redis/v9"
)

func StartGame(
	client *redis.Client,
	roomID string,
	userId string,
	messageIDs ...string,
) error {
	ctx := context.Background()
	roomKey := "room:" + roomID
	messageKey := messageKeyFromIDs(messageIDs)
	watchKeys := []string{roomKey}
	if messageKey != "" {
		watchKeys = append(watchKeys, messageKey, message.LeaseKey(messageKey))
	}

	return client.Watch(ctx, func(tx *redis.Tx) error {
		if err := message.EnsureProcessing(ctx, tx, messageKey, message.OwnerTokenFromIDs(messageIDs)); err != nil {
			return err
		}

		// Read current room
		roomJSON, err := tx.Get(ctx, roomKey).Result()
		if err != nil {
			return err
		}

		var room entity.Room
		if err := json.Unmarshal(
			[]byte(roomJSON),
			&room,
		); err != nil {
			return err
		}

		// Make sure user is the hoster
		if room.HosterID != userId {
			return errors.New("only the hoster can start the game")
		}

		// Make sure room is still waiting
		if room.Status != entity.RoomStatusWaiting {
			return errors.New("game has already started")
		}

		// Make sure all users are prepared
		if len(room.Prepared) != len(room.UserIDs) {
			return errors.New("not all users are prepared")
		}

		// at least 2 players
		if len(room.UserIDs) < 2 {
			return errors.New("not enough players to start the game")
		}

		// Update room status
		room.Status = entity.RoomStatusInGame
		// RPC callers append the generated GameInstance ID after the existing
		// message-id idempotency tuple. Internal legacy callers may omit it.
		if len(messageIDs) > 3 {
			room.GameInstanceID = messageIDs[3]
		}

		newRoomJSON, err := json.Marshal(room)
		if err != nil {
			return err
		}

		// Commit
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {

			// Update room
			pipe.Set(
				ctx,
				roomKey,
				newRoomJSON,
				0,
			)

			// Update all users
			for _, userID := range room.UserIDs {
				userStatusKey := "user_status:" + userID

				userStatus := entity.UserStatus{
					UserID:           userID,
					Status:           entity.UserStatusInGame,
					RoomID:           roomID,
					ConnectionStatus: connectionStatusFor(room.DisconnectedUserIDs, userID),
				}

				userStatusJSON, err := json.Marshal(userStatus)
				if err != nil {
					return err
				}

				pipe.Set(
					ctx,
					userStatusKey,
					userStatusJSON,
					0,
				)
			}
			message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))

			return nil
		})

		return err
	}, watchKeys...)
}
