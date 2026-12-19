package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"room/internal/entity"
	"room/internal/operation"
	"room/internal/service"
	pb "room/proto/gen"
)

func (s *RoomServer) StartGame(ctx context.Context, req *pb.StartGameRequest) (*pb.StartGameResponse, error) {
	instanceID, err := newGameInstanceID()
	if err != nil {
		return nil, err
	}
	result, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.StartRoomGameWithEligibility(s.client, req.GetRoomId(), req.GetUserId(), instanceID, req.GetGameMode(), req.GetLeagueEligibleIds(), messageID, ownerToken)
	})
	if errors.Is(err, entity.ErrLeagueEligibility) {
		return nil, status.Error(codes.PermissionDenied, err.Error())
	}
	if errors.Is(err, operation.ErrInvalidMode) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if errors.Is(err, operation.ErrInvalidRoster) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	if err != nil {
		return nil, err
	}
	var cached operation.StartResult
	if string(result) == "true" {
		cached.Result = true
	} else if err := json.Unmarshal(result, &cached); err != nil {
		return nil, err
	}
	// Older cached starts do not contain the room and host fields.
	if cached.RequestedMode != req.GetGameMode() || (cached.RoomID != "" && (cached.RoomID != req.GetRoomId() || cached.HostID != req.GetUserId())) {
		return nil, status.Error(codes.InvalidArgument, "start request differs from the original")
	}
	return &pb.StartGameResponse{RoomType: cached.RoomType, Result: cached.Result, Searching: cached.Searching, GameInstanceId: cached.GameInstanceID, GameMode: cached.GameMode, UserIds: cached.UserIDs}, nil
}

func (s *RoomServer) EndGame(ctx context.Context, req *pb.EndGameRequest) (*pb.EndGameResponse, error) {
	if req.GetGameInstanceId() != "" && req.GetMessageId() == "" {
		return nil, errors.New("message_id is required for game completion")
	}
	if req.GetGameInstanceId() != "" {
		err := service.CompleteRoomGame(s.client, req.GetRoomId(), req.GetGameInstanceId(), req.GetMessageId())
		if errors.Is(err, operation.ErrGameInstanceMismatch) {
			s.logger.InfoContext(ctx, "ignored stale game completion",
				"game_instance_id", req.GetGameInstanceId(), "room_id", req.GetRoomId(), "completion_id", req.GetMessageId())
			return &pb.EndGameResponse{Result: false}, nil
		}
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to apply game completion to room",
				"game_instance_id", req.GetGameInstanceId(), "room_id", req.GetRoomId(), "completion_id", req.GetMessageId(), "error", err)
			return nil, status.Errorf(codes.Unavailable, "failed to apply game completion: %v", err)
		}
		s.logger.InfoContext(ctx, "room state updated after game completion",
			"game_instance_id", req.GetGameInstanceId(), "room_id", req.GetRoomId(), "completion_id", req.GetMessageId())
		return &pb.EndGameResponse{Result: true}, nil
	}
	_, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.EndRoomGame(s.client, req.GetRoomId(), messageID, ownerToken, "true")
	})
	if err != nil {
		return nil, err
	}
	return &pb.EndGameResponse{Result: true}, nil
}

func newGameInstanceID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return "game-" + hex.EncodeToString(value[:]), nil
}
