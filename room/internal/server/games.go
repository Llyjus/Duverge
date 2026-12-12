package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"room/internal/operation"
	"room/internal/service"
	pb "room/proto/gen"
)

func (s *RoomServer) StartGame(ctx context.Context, req *pb.StartGameRequest) (*pb.StartGameResponse, error) {
	instanceID, err := newGameInstanceID()
	if err != nil {
		return nil, err
	}
	responseJSON, err := json.Marshal(&pb.StartGameResponse{Result: true, GameInstanceId: instanceID})
	if err != nil {
		return nil, err
	}
	result, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.StartRoomGame(s.client, req.GetRoomId(), req.GetUserId(), messageID, ownerToken, string(responseJSON), instanceID)
	})
	if err != nil {
		return nil, err
	}
	response := new(pb.StartGameResponse)
	if err := json.Unmarshal(result, response); err != nil {
		// Support replay of successful StartGame results cached before the
		// GameInstance ID was added to this response.
		if string(result) != "true" {
			return nil, err
		}
		response.Result = true
	}
	return response, nil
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
