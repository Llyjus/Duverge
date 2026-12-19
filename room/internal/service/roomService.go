package service

import (
	"context"
	"encoding/json"
	"errors"

	"room/internal/entity"
	"room/internal/function"
	"room/internal/message"
	"room/internal/operation"

	redis "github.com/redis/go-redis/v9"
)

var errRoomCodeExists = errors.New("room code already exists")

func GetRoomUsers(
	client *redis.Client,
	roomId string,
) ([]string, error) {
	room, err := operation.GetRoom(client, roomId)
	if err != nil {
		return nil, err
	}

	if room == nil {
		return nil, nil
	}

	return room.UserIDs, nil
}

func CreateRoom(
	client *redis.Client,
	HosterID string,
	messageIDs ...string,
) (roomId string,
	err error) {
	return CreateConfiguredRoom(client, HosterID, entity.Options{}, messageIDs...)
}
func CreateConfiguredRoom(client *redis.Client, HosterID string, options entity.Options, messageIDs ...string) (string, error) {
	return CreateConfiguredRoomWithEligibility(client, HosterID, options, nil, messageIDs...)
}

func CreateConfiguredRoomWithEligibility(client *redis.Client, HosterID string, options entity.Options, eligible []string, messageIDs ...string) (string, error) {
	ctx := context.Background()
	messageKey := messageKeyFromIDs(messageIDs)
	userStatusKey := "user_status:" + HosterID

	for {
		roomCode := function.GenerateRoomCode()
		if len(messageIDs) >= 3 {
			messageIDs[2] = roomCode
		}
		roomKey := "room:" + roomCode
		watchKeys := []string{roomKey, userStatusKey}
		if messageKey != "" {
			watchKeys = append(watchKeys, messageKey, message.LeaseKey(messageKey))
		}
		err := client.Watch(ctx, func(tx *redis.Tx) error {
			if err := message.EnsureProcessing(ctx, tx, messageKey, message.OwnerTokenFromIDs(messageIDs)); err != nil {
				return err
			}
			_, err := tx.Get(ctx, roomKey).Result()
			if err == nil {
				return errRoomCodeExists
			}
			if err != redis.Nil {
				return err
			}

			// Do not strand an existing party or override in-game membership.
			if value, e := tx.Get(ctx, userStatusKey).Bytes(); e == nil {
				var current entity.UserStatus
				if json.Unmarshal(value, &current) != nil || current.Status != entity.UserStatusInLobby {
					return entity.ErrLobby
				}
			} else if e != redis.Nil {
				return e
			}
			room := &entity.Room{
				RoomID:      roomCode,
				MaximumSize: 4,
				UserIDs:     []string{HosterID},
				HosterID:    HosterID,
				Status:      entity.RoomStatusWaiting,
			}
			if err := room.Configure(options); err != nil {
				return err
			}
			if err := entity.CheckLeagueEligibility(room.Kind, eligible, HosterID); err != nil {
				return err
			}
			roomJSON, err := json.Marshal(room)
			if err != nil {
				return err
			}
			userStatus := &entity.UserStatus{
				UserID: HosterID,
				Status: entity.UserStatusInRoom,
				RoomID: roomCode,
			}
			userStatusJSON, err := json.Marshal(userStatus)
			if err != nil {
				return err
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Set(ctx, roomKey, roomJSON, 0)
				pipe.Set(ctx, userStatusKey, userStatusJSON, 0)
				message.QueueCompletion(ctx, pipe, messageKey, message.ResponseFromIDs(messageIDs))
				return nil
			})
			return err
		}, watchKeys...)
		if errors.Is(err, errRoomCodeExists) {
			continue
		}
		if err != nil {
			return "", err
		}
		return roomCode, nil
	}
}

func messageKeyFromIDs(messageIDs []string) string {
	if len(messageIDs) == 0 || messageIDs[0] == "" {
		return ""
	}
	return message.Key(messageIDs[0])
}

func StartRoomGame(
	client *redis.Client,
	roomID string,
	userId string,
	messageIDs ...string,
) error {
	return StartRoomGameWithMode(client, roomID, userId, "", "", messageIDs...)
}

func StartRoomGameWithMode(client *redis.Client, roomID, userId, instanceID, mode string, messageIDs ...string) error {
	return StartRoomGameWithEligibility(client, roomID, userId, instanceID, mode, nil, messageIDs...)
}

func StartRoomGameWithEligibility(client *redis.Client, roomID, userId, instanceID, mode string, eligible []string, messageIDs ...string) error {
	var err error

	for i := 0; i < 12; i++ {
		err = operation.StartGameWithEligibility(client, roomID, userId, instanceID, mode, eligible, messageIDs...)

		if err == nil {
			return nil
		}

		if err != redis.TxFailedErr {
			return err
		}
	}

	return err
}

func EndRoomGame(
	client *redis.Client,
	roomID string,
	messageIDs ...string,
) error {
	var err error

	for i := 0; i < 3; i++ {
		err = operation.EndGame(client, roomID, messageIDs...)

		if err == nil {
			return nil
		}
	}

	return err
}

func CompleteRoomGame(client *redis.Client, roomID, gameInstanceID, completionID string) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		err = operation.CompleteGame(client, roomID, gameInstanceID, completionID)
		if err == nil || !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
	return err
}
