package operation

import (
	"context"
	"encoding/json"
	"errors"

	"room/internal/entity"
	"room/internal/message"

	redis "github.com/redis/go-redis/v9"
)

func ExitRoom(
	client *redis.Client,
	roomID string,
	userId string,
	messageIDs ...string,
) error {
	ctx := context.Background()

	userStatusKey := "user_status:" + userId
	roomKey := "room:" + roomID
	messageKey := messageKeyFromIDs(messageIDs)
	watchKeys := []string{userStatusKey, roomKey}
	if messageKey != "" {
		watchKeys = append(watchKeys, messageKey, message.LeaseKey(messageKey))
	}

	return client.Watch(ctx, func(tx *redis.Tx) error {
		if err := message.EnsureProcessing(ctx, tx, messageKey, message.OwnerTokenFromIDs(messageIDs)); err != nil {
			return err
		}

		// Read current user status
		userStatusJSON, err := tx.Get(ctx, userStatusKey).Result()
		if err != nil {
			return err
		}

		// Read current room
		roomJSON, err := tx.Get(ctx, roomKey).Result()
		if err != nil {
			return err
		}

		var userStatus entity.UserStatus
		if err := json.Unmarshal(
			[]byte(userStatusJSON),
			&userStatus,
		); err != nil {
			return err
		}

		var room entity.Room
		if err := json.Unmarshal(
			[]byte(roomJSON),
			&room,
		); err != nil {
			return err
		}

		// Make sure user is still in room
		if userStatus.Status != entity.UserStatusInRoom {
			return errors.New("user is not in room")
		}

		if room.Status != entity.RoomStatusWaiting || !containsID(room.UserIDs, userId) || userStatus.RoomID != "" && userStatus.RoomID != roomID {
			return entity.ErrLobby
		}
		// Delete user
		if err := DeleteUser(&room, userId); err != nil {
			return err
		}

		// Change status
		userStatus.Status = entity.UserStatusInLobby
		userStatus.RoomID = ""
		userStatus.ConnectionStatus = ""

		newStatusJSON, err := json.Marshal(userStatus)
		if err != nil {
			return err
		}

		newRoomJSON, err := json.Marshal(room)
		if err != nil {
			return err
		}

		// Commit
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, userStatusKey, newStatusJSON, 0)

			// if room is empty, delete it, otherwise update it
			if len(room.UserIDs) == 0 {
				pipe.Del(ctx, roomKey)
			} else {
				pipe.Set(ctx, roomKey, newRoomJSON, 0)
			}
			message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))

			return nil
		})

		return err

	}, watchKeys...)
}

func JoinRoom(
	client *redis.Client,
	roomID string,
	userId string,
	messageIDs ...string,
) error {
	return JoinTeam(client, roomID, userId, 0, messageIDs...)
}
func JoinTeam(client *redis.Client, roomID, userId string, team int32, messageIDs ...string) error {
	ctx := context.Background()
	userStatusKey := "user_status:" + userId
	roomKey := "room:" + roomID
	messageKey := messageKeyFromIDs(messageIDs)
	watchKeys := []string{userStatusKey, roomKey}
	if messageKey != "" {
		watchKeys = append(watchKeys, messageKey, message.LeaseKey(messageKey))
	}

	return client.Watch(ctx, func(tx *redis.Tx) error {
		if err := message.EnsureProcessing(ctx, tx, messageKey, message.OwnerTokenFromIDs(messageIDs)); err != nil {
			return err
		}

		// Read current user status
		userStatusJSON, err := tx.Get(ctx, userStatusKey).Result()
		if err != nil {
			return err
		}

		// Read current room
		roomJSON, err := tx.Get(ctx, roomKey).Result()
		if err != nil {
			return err
		}

		var userStatus entity.UserStatus
		if err := json.Unmarshal(
			[]byte(userStatusJSON),
			&userStatus,
		); err != nil {
			return err
		}

		var room entity.Room
		if err := json.Unmarshal(
			[]byte(roomJSON),
			&room,
		); err != nil {
			return err
		}

		// Make sure user is in lobby
		if userStatus.Status != entity.UserStatusInLobby {
			return errors.New("user is already in a room")
		}

		// Make sure room is still waiting
		if room.Status != entity.RoomStatusWaiting {
			return errors.New("room has already started or deleted")
		}

		// Make sure room is not full
		if int64(len(room.UserIDs)) >= room.MaximumSize {
			return errors.New("room is full")
		}

		// Add user to room
		if err := room.AddMember(userId, team); err != nil {
			return err
		}

		// Change user status
		userStatus.Status = entity.UserStatusInRoom
		userStatus.RoomID = roomID
		userStatus.ConnectionStatus = ""

		// Marshal
		newRoomJSON, err := json.Marshal(room)
		if err != nil {
			return err
		}

		newStatusJSON, err := json.Marshal(userStatus)
		if err != nil {
			return err
		}

		// Commit
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(
				ctx,
				userStatusKey,
				newStatusJSON,
				0,
			)

			pipe.Set(
				ctx,
				roomKey,
				newRoomJSON,
				0,
			)
			message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))

			return nil
		})

		return err

	}, watchKeys...)
}

func SetPreparation(
	client *redis.Client,
	roomID string,
	userId string,
	targetIfPrepared bool,
	messageIDs ...string,
) error {
	ctx := context.Background()

	userStatusKey := "user_status:" + userId
	roomKey := "room:" + roomID
	messageKey := messageKeyFromIDs(messageIDs)
	watchKeys := []string{userStatusKey, roomKey}
	if messageKey != "" {
		watchKeys = append(watchKeys, messageKey, message.LeaseKey(messageKey))
	}

	return client.Watch(ctx, func(tx *redis.Tx) error {
		if err := message.EnsureProcessing(ctx, tx, messageKey, message.OwnerTokenFromIDs(messageIDs)); err != nil {
			return err
		}

		// Read user status
		userStatusJSON, err := tx.Get(ctx, userStatusKey).Result()
		if err != nil {
			return err
		}

		// Read room
		roomJSON, err := tx.Get(ctx, roomKey).Result()
		if err != nil {
			return err
		}

		var userStatus entity.UserStatus
		if err := json.Unmarshal([]byte(userStatusJSON), &userStatus); err != nil {
			return err
		}

		var room entity.Room
		if err := json.Unmarshal([]byte(roomJSON), &room); err != nil {
			return err
		}

		// User must be in room
		if userStatus.Status != entity.UserStatusInRoom {
			return errors.New("user is not in room")
		}

		// Room must still be waiting
		if room.Status != entity.RoomStatusWaiting {
			return errors.New("game has already started")
		}

		if !containsID(room.UserIDs, userId) || userStatus.RoomID != "" && userStatus.RoomID != roomID {
			return entity.ErrLobby
		}
		// Set preparation status
		changed := false
		if targetIfPrepared {
			// Already prepared
			alreadyPrepared := false
			for _, id := range room.Prepared {
				if id == userId {
					alreadyPrepared = true
					break
				}
			}
			if !alreadyPrepared {
				room.Prepared = append(room.Prepared, userId)
				changed = true
			}

		} else {
			// Cancel preparation
			for i, id := range room.Prepared {
				if id == userId {
					room.Prepared = append(
						room.Prepared[:i],
						room.Prepared[i+1:]...,
					)
					changed = true
					break
				}
			}
		}

		var newRoomJSON []byte
		if changed {
			newRoomJSON, err = json.Marshal(room)
			if err != nil {
				return err
			}
		}

		// Commit
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if changed {
				pipe.Set(ctx, roomKey, newRoomJSON, 0)
			}
			message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))
			return nil
		})

		return err

	}, watchKeys...)
}
