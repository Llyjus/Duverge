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

		// A matched room temporarily owns the four sessions. Restore each
		// original party (including its local team labels) in the same commit
		// as completion, including compensating starts and orphan cleanup.
		parties := room.Parties
		if len(parties) == 0 {
			parties = []entity.Room{room}
		}
		disconnectedUsers := map[string]bool{}
		for _, u := range room.DisconnectedUserIDs {
			disconnectedUsers[u] = true
		}
		userStatuses := map[string][]byte{}
		updates := map[string][]byte{}
		for _, party := range parties {
			if party.RoomID == "" {
				party.RoomID = roomID
			}
			key := "room:" + party.RoomID
			if party.RoomID != roomID {
				if e := tx.Watch(ctx, key).Err(); e != nil {
					return e
				}
				raw, e := tx.Get(ctx, key).Bytes()
				if e != nil {
					return e
				}
				var held entity.Room
				if json.Unmarshal(raw, &held) != nil || held.Status != entity.Matched || held.ActiveRoom != roomID || held.GameInstanceID != room.GameInstanceID {
					return ErrGameInstanceMismatch
				}
			}
			original := party.UserIDs
			party.UserIDs = nil
			for _, u := range original {
				state := entity.UserStatus{UserID: u}
				raw, e := tx.Get(ctx, "user_status:"+u).Bytes()
				if e == nil {
					if e = json.Unmarshal(raw, &state); e != nil {
						return e
					}
				} else if e != redis.Nil {
					return e
				}
				if disconnectedUsers[u] || state.ConnectionStatus == entity.UserConnectionStatusDisconnected {
					disconnectedUsers[u] = true
					delete(party.Teams, u)
					continue
				}
				state.RoomID = party.RoomID
				state.Status = entity.UserStatusInRoom
				userStatuses[u], err = json.Marshal(state)
				if err != nil {
					return err
				}
				party.UserIDs = append(party.UserIDs, u)
			}
			party.DisconnectedUserIDs = nil
			party.Status = entity.RoomStatusWaiting
			party.GameInstanceID = ""
			party.ActiveRoom = ""
			party.Prepared = []string{}
			party.Swaps = nil
			party.Invites = nil
			if len(party.UserIDs) == 0 {
				updates[key] = nil
				continue
			}
			if !containsID(party.UserIDs, party.HosterID) {
				party.HosterID = party.UserIDs[0]
			}
			updates[key], err = json.Marshal(party)
			if err != nil {
				return err
			}
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if leaseKey != "" {
				pipe.Del(ctx, checkpointKey)
			}
			for key, value := range updates {
				if value == nil {
					pipe.Del(ctx, key)
				} else {
					pipe.Set(ctx, key, value, 0)
				}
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
