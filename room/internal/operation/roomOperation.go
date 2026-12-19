package operation

import (
	"context"
	"encoding/json"
	"errors"

	"room/internal/entity"
	"room/internal/message"

	redis "github.com/redis/go-redis/v9"
)

var ErrGameInstanceMismatch = errors.New("game instance does not own the room")

func GetRoom(
	client *redis.Client,
	roomId string,
) (
	*entity.Room,
	error) {
	roomKey := "room:" + roomId

	// Get the room from Redis
	roomJSON, err := client.Get(context.Background(), roomKey).Result()
	if err == redis.Nil {
		return nil, nil // Room not found
	} else if err != nil {
		return nil, err
	}

	// Unmarshal the JSON into a Room struct
	var room entity.Room
	err = json.Unmarshal([]byte(roomJSON), &room)
	if err != nil {
		return nil, err
	}

	return &room, nil
}

func CheckRoomIsEmpty(
	room *entity.Room,
) (bool, error) {
	return len(room.UserIDs) == 0, nil
}

func UpdateRoom(
	client *redis.Client,
	room *entity.Room,
) error {
	roomKey := "room:" + room.RoomID

	roomJSON, err := json.Marshal(room)
	if err != nil {
		return err
	}

	return client.Set(
		context.Background(),
		roomKey,
		roomJSON,
		0,
	).Err()
}

func DeleteRoom(
	client *redis.Client,
	roomId string,
) error {
	roomKey := "room:" + roomId

	return client.Del(context.Background(), roomKey).Err()
}

func EndGame(
	client *redis.Client,
	roomID string,
	messageIDs ...string,
) error {
	gameInstanceID := ""
	if len(messageIDs) > 3 {
		gameInstanceID = messageIDs[3]
	}
	return endGame(client, roomID, messageIDs, gameInstanceID, "", nil)
}

// CompleteGame atomically deduplicates a Game Server completion event and
// applies the existing room cleanup only if that instance still owns the room.
func CompleteGame(client *redis.Client, roomID, gameInstanceID, completionID string) error {
	if roomID == "" || gameInstanceID == "" || completionID == "" {
		return errors.New("room ID, GameInstance ID, and completion ID are required")
	}
	return endGame(client, roomID, nil, gameInstanceID, completionID, nil)
}

func endGame(client *redis.Client, roomID string, messageIDs []string, gameInstanceID, completionID string, orphan *string) error {
	ctx := context.Background()
	messageKey := messageKeyFromIDs(messageIDs)
	completionKey := ""
	if completionID != "" {
		completionKey = "game_completion:" + completionID
	}
	roomSnapshot, err := GetRoom(client, roomID)
	if err != nil {
		return err
	}
	if completionID == "" && gameInstanceID != "" && (roomSnapshot == nil || roomSnapshot.GameInstanceID != gameInstanceID) {
		return ErrGameInstanceMismatch
	}

	roomKey := "room:" + roomID
	watchKeys := []string{roomKey}
	leaseKey := ""
	checkpointKey := "game_match:" + gameInstanceID
	if orphan != nil {
		watchKeys = append(watchKeys, checkpointKey)
		leaseKey = orphanLease(*orphan)
		if leaseKey != "" {
			watchKeys = append(watchKeys, leaseKey)
		}
	}
	if roomSnapshot != nil {
		for _, userID := range append(append([]string{}, roomSnapshot.UserIDs...), roomSnapshot.DisconnectedUserIDs...) {
			watchKeys = append(watchKeys, "user_status:"+userID)
		}
	}
	if messageKey != "" {
		watchKeys = append(watchKeys, messageKey, message.LeaseKey(messageKey))
	}
	if completionKey != "" {
		watchKeys = append(watchKeys, completionKey)
	}

	return client.Watch(ctx, func(tx *redis.Tx) error {
		if orphan != nil {
			current, err := tx.Get(ctx, checkpointKey).Result()
			if err != nil && err != redis.Nil {
				return err
			}
			if leaseKey != "" {
				n, err := tx.Exists(ctx, leaseKey).Result()
				if err != nil {
					return err
				}
				if n != 0 {
					return redis.TxFailedErr
				}
			}
			if current != *orphan {
				return redis.TxFailedErr
			}
		}
		if completionKey != "" {
			if _, err := tx.Get(ctx, completionKey).Result(); err == nil {
				return nil
			} else if err != redis.Nil {
				return err
			}
		}
		if err := message.EnsureProcessing(ctx, tx, messageKey, message.OwnerTokenFromIDs(messageIDs)); err != nil {
			return err
		}
		roomJSON, err := tx.Get(ctx, roomKey).Result()
		if err == redis.Nil {
			if gameInstanceID != "" {
				return ErrGameInstanceMismatch
			}
			_, err := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))
				return nil
			})
			return err
		}
		if err != nil {
			return err
		}
		var room entity.Room
		if err := json.Unmarshal([]byte(roomJSON), &room); err != nil {
			return err
		}
		if roomSnapshot == nil || !sameIDs(roomSnapshot.UserIDs, room.UserIDs) || !sameIDs(roomSnapshot.DisconnectedUserIDs, room.DisconnectedUserIDs) {
			return redis.TxFailedErr
		}
		if gameInstanceID != "" && room.GameInstanceID != gameInstanceID {
			return ErrGameInstanceMismatch
		}
		if room.Status != entity.RoomStatusInGame && room.Status != entity.RoomStatusFinished {
			if completionKey != "" {
				return ErrGameInstanceMismatch
			}
			_, err := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))
				return nil
			})
			return err
		}

		remainingUsers := make([]string, 0, len(room.UserIDs))
		disconnectedUsers := make(map[string]struct{})
		userStatuses := make(map[string][]byte, len(room.UserIDs))
		for _, userID := range room.UserIDs {
			status := entity.UserStatus{UserID: userID, Status: entity.UserStatusInRoom, RoomID: roomID}
			statusJSON, err := tx.Get(ctx, "user_status:"+userID).Result()
			if err == nil {
				if err := json.Unmarshal([]byte(statusJSON), &status); err != nil {
					return err
				}
			} else if err != redis.Nil {
				return err
			}
			if containsID(room.DisconnectedUserIDs, userID) || status.ConnectionStatus == entity.UserConnectionStatusDisconnected {
				disconnectedUsers[userID] = struct{}{}
				continue
			}
			status.Status = entity.UserStatusInRoom
			status.RoomID = roomID
			encodedStatus, err := json.Marshal(status)
			if err != nil {
				return err
			}
			userStatuses[userID] = encodedStatus
			remainingUsers = append(remainingUsers, userID)
		}
		for _, userID := range room.DisconnectedUserIDs {
			disconnectedUsers[userID] = struct{}{}
		}

		room.UserIDs = remainingUsers
		for u := range disconnectedUsers {
			room.ForgetMember(u)
		}
		room.DisconnectedUserIDs = nil
		room.Status = entity.RoomStatusWaiting
		room.GameInstanceID = ""
		room.Prepared = []string{}
		if len(room.UserIDs) > 0 && !containsID(room.UserIDs, room.HosterID) {
			var updatedRoom *entity.Room
			updatedRoom, err = RandomHoster(&room)
			if err != nil {
				return err
			}
			room = *updatedRoom
		}
		updatedRoomJSON, err := json.Marshal(room)
		if err != nil {
			return err
		}

		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if leaseKey != "" {
				pipe.Del(ctx, checkpointKey)
			}
			if len(room.UserIDs) == 0 {
				pipe.Del(ctx, roomKey)
			} else {
				pipe.Set(ctx, roomKey, updatedRoomJSON, 0)
			}
			for userID, statusJSON := range userStatuses {
				pipe.Set(ctx, "user_status:"+userID, statusJSON, 0)
			}
			for userID := range disconnectedUsers {
				pipe.Del(ctx, "user_status:"+userID)
			}
			message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))
			if completionKey != "" {
				pipe.Set(ctx, completionKey, "completed", message.ResultTTL)
			}
			return nil
		})
		return err
	}, watchKeys...)
}

func sameIDs(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func connectionStatusFor(disconnectedUserIDs []string, userID string) string {
	if containsID(disconnectedUserIDs, userID) {
		return entity.UserConnectionStatusDisconnected
	}
	return ""
}
