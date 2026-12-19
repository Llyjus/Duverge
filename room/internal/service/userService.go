package service

import (
	"context"
	"errors"

	"room/internal/entity"
	"room/internal/message"
	"room/internal/operation"

	redis "github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func HandleDisconnect(ctx context.Context, client *redis.Client, userID, sessionID string, messageIDs ...string) error {
	messageID := ""
	if len(messageIDs) > 0 {
		messageID = messageIDs[0]
	}
	ownerToken := message.OwnerTokenFromIDs(messageIDs)
	completeNoop := func() error {
		if messageID == "" {
			return nil
		}
		return operation.CompleteMessageNoop(ctx, client, messageID, ownerToken)
	}
	if userID == "" || sessionID == "" {
		return status.Error(codes.InvalidArgument, "user_id and session_id are required")
	}
	currentSession, err := operation.IsCurrentSession(ctx, client, userID, sessionID)
	if err != nil {
		return err
	}
	if !currentSession {
		return completeNoop()
	}

	for attempt := 0; attempt < 3; attempt++ {
		userStatus, err := operation.GetUserStatus(ctx, client, userID)
		if err != nil {
			return err
		}
		if userStatus == nil || userStatus.Status == entity.UserStatusInLobby {
			return completeNoop()
		}

		roomID := userStatus.RoomID
		if roomID == "" {
			roomID, err = operation.FindRoomIDByUser(ctx, client, userID)
			if err != nil {
				return err
			}
		}

		if userStatus.Status == entity.UserStatusInGame {
			err = operation.MarkUserDisconnected(ctx, client, roomID, userID, sessionID, messageID, ownerToken)
			if errors.Is(err, operation.ErrStaleSession) {
				return completeNoop()
			}
			if errors.Is(err, operation.ErrUserNotInGame) {
				if roomID == "" {
					err = operation.DeleteUserStatusIfCurrentSession(ctx, client, userID, sessionID, messageID, ownerToken)
				} else {
					err = operation.RemoveDisconnectedUser(ctx, client, roomID, userID, sessionID, messageID, ownerToken)
					if errors.Is(err, operation.ErrStaleSession) {
						return completeNoop()
					}
					if errors.Is(err, operation.ErrUserIsInGame) {
						err = operation.MarkUserDisconnected(ctx, client, roomID, userID, sessionID, messageID, ownerToken)
					}
				}
			}
			if errors.Is(err, operation.ErrStaleSession) {
				return completeNoop()
			}
			if errors.Is(err, operation.ErrUserNotInGame) || err == redis.TxFailedErr {
				continue
			}
			return err
		}

		if userStatus.Status != entity.UserStatusInRoom {
			return completeNoop()
		}
		if roomID == "" {
			err = operation.DeleteUserStatusIfCurrentSession(ctx, client, userID, sessionID, messageID, ownerToken)
			if errors.Is(err, operation.ErrStaleSession) {
				return completeNoop()
			}
			return err
		}

		err = operation.RemoveDisconnectedUser(ctx, client, roomID, userID, sessionID, messageID, ownerToken)
		if errors.Is(err, operation.ErrStaleSession) {
			return completeNoop()
		}
		if errors.Is(err, operation.ErrUserIsInGame) {
			err = operation.MarkUserDisconnected(ctx, client, roomID, userID, sessionID, messageID, ownerToken)
			if errors.Is(err, operation.ErrStaleSession) {
				return completeNoop()
			}
			if errors.Is(err, operation.ErrUserNotInGame) {
				continue
			}
		}
		if err == redis.TxFailedErr {
			continue
		}
		return err
	}
	return redis.TxFailedErr
}

func AddUserToRoom(
	client *redis.Client,
	roomId string,
	userId string,
	messageIDs ...string,
) error {
	return AddUserToTeam(client, roomId, userId, 0, messageIDs...)
}
func AddUserToTeam(client *redis.Client, roomId, userId string, team int32, messageIDs ...string) error {
	return AddUserToTeamWithEligibility(client, roomId, userId, team, nil, "", messageIDs...)
}

func AddUserToTeamWithEligibility(client *redis.Client, roomId, userId string, team int32, eligible []string, inviter string, messageIDs ...string) error {
	var err error

	for i := 0; i < 3; i++ {
		err = operation.JoinTeamWithEligibility(client, roomId, userId, team, eligible, inviter, messageIDs...)

		if err == nil {
			return nil
		}

		if err != redis.TxFailedErr {
			return err
		}
	}

	return err
}

func DeleteUserFromRoom(
	client *redis.Client,
	roomId string,
	userId string,
	messageIDs ...string,
) error {
	var err error

	for i := 0; i < 3; i++ {
		err = operation.ExitRoom(client, roomId, userId, messageIDs...)

		if err == nil {
			return nil
		}

		if len(messageIDs) > 0 {
			return err
		}

		if err != redis.TxFailedErr {
			return err
		}
	}

	// check if the room is empty and delete it if necessary
	room, err := operation.GetRoom(client, roomId)
	if err != nil {
		return err
	}
	if room == nil {
		return nil
	}
	res, err := operation.CheckRoomIsEmpty(room)
	if err != nil {
		return err
	}
	if res {
		return operation.DeleteRoom(client, roomId)
	}

	return err
}

func SetUserPreparation(
	client *redis.Client,
	roomID string,
	userId string,
	targetIfPrepared bool,
	messageIDs ...string,
) error {
	var err error

	for i := 0; i < 3; i++ {
		err = operation.SetPreparation(
			client,
			roomID,
			userId,
			targetIfPrepared,
			messageIDs...,
		)

		if err == nil {
			return nil
		}

		if err != redis.TxFailedErr {
			return err
		}
	}

	return err
}
