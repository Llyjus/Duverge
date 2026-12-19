package operation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"room/internal/entity"
	"room/internal/message"

	redis "github.com/redis/go-redis/v9"
)

type StartResult struct {
	RoomType       string   `json:"room_type,omitempty"`
	Searching      bool     `json:"searching,omitempty"`
	Result         bool     `json:"result"`
	GameInstanceID string   `json:"game_instance_id"`
	GameMode       string   `json:"game_mode,omitempty"`
	UserIDs        []string `json:"user_ids,omitempty"`
	RoomID         string   `json:"room_id"`
	HostID         string   `json:"host_id"`
	RequestedMode  string   `json:"requested_mode,omitempty"`
}

var ErrInvalidMode = errors.New("game_mode must be solo or duo")
var ErrInvalidRoster = errors.New("invalid party size, team selection or readiness")

func StartGame(
	client *redis.Client,
	roomID string,
	userId string,
	messageIDs ...string,
) error {
	return StartGameWithMode(client, roomID, userId, "", "", messageIDs...)
}

func StartGameWithMode(client *redis.Client, roomID, userId, instanceID, mode string, messageIDs ...string) error {
	return StartGameWithEligibility(client, roomID, userId, instanceID, mode, nil, messageIDs...)
}

func StartGameWithEligibility(client *redis.Client, roomID, userId, instanceID, mode string, eligible []string, messageIDs ...string) error {
	if mode != "" && mode != "solo" && mode != "duo" {
		return ErrInvalidMode
	}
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
			return fmt.Errorf("%w: only the hoster can start the game", ErrInvalidRoster)
		}

		// Make sure room is still waiting
		if room.Status != entity.RoomStatusWaiting {
			return fmt.Errorf("%w: game has already started", ErrInvalidRoster)
		}

		if err := entity.CheckLeagueEligibility(room.Kind, eligible, room.UserIDs...); err != nil {
			return err
		}
		// Make sure all users are prepared
		if len(room.Prepared) != len(room.UserIDs) {
			return fmt.Errorf("%w: not all users are prepared", ErrInvalidRoster)
		}

		result := StartResult{RoomType: room.Kind, Result: true, RoomID: roomID, HostID: userId, GameInstanceID: instanceID, RequestedMode: mode, GameMode: mode}
		if room.Kind != "" && room.Kind != entity.Custom {
			return search(ctx, tx, room, result, messageKey)
		}
		// at least 2 players
		if len(room.UserIDs) < 2 {
			return fmt.Errorf("%w: not enough players to start the game", ErrInvalidRoster)
		}

		// Freeze the roster in the same watched transaction as the start.

		if room.Mode != "" {
			if mode != "" && mode != room.Mode {
				return ErrInvalidMode
			}
			if room.Mode == entity.Duo || room.Mode == entity.Solo {
				mode = room.Mode
				result.GameMode = mode
			}
		}
		if mode != "" || len(room.UserIDs) >= 4 {
			if len(room.UserIDs) > 4 || len(room.UserIDs) != 4 && (mode != entity.Solo || room.Kind != entity.Custom) {
				return ErrInvalidRoster
			}
			members := make(map[string]bool, 4)
			for _, id := range room.UserIDs {
				if strings.TrimSpace(id) == "" || members[id] {
					return ErrInvalidRoster
				}
				members[id] = true
			}
			if !members[userId] {
				return ErrInvalidRoster
			}
			for _, id := range room.Prepared {
				if !members[id] {
					return ErrInvalidRoster
				}
				delete(members, id)
			}
			if mode == "" {
				result.GameMode = "solo"
			}
			result.UserIDs, err = room.Roster()
			if err != nil {
				return ErrInvalidRoster
			}
		}
		room.Swaps = nil
		room.Invites = nil
		room.Status = entity.RoomStatusInGame
		room.GameInstanceID = instanceID
		response, err := json.Marshal(result)
		if err != nil {
			return err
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
			message.QueueCompletion(ctx, pipe, messageKey, string(response))

			return nil
		})

		return err
	}, watchKeys...)
}
