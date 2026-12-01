package server

import (
	"context"

	"room/internal/service"
	pb "room/proto/gen"
)

func (s *RoomServer) StartGame(
	ctx context.Context,
	req *pb.StartGameRequest,
) (*pb.StartGameResponse, error) {

	_, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.StartRoomGame(s.client, req.GetRoomId(), req.GetUserId(), messageID, ownerToken, "true")
	})
	if err != nil {
		return nil, err
	}

	return &pb.StartGameResponse{
		Result: true,
	}, nil
}

func (s *RoomServer) EndGame(
	ctx context.Context,
	req *pb.EndGameRequest,
) (*pb.EndGameResponse, error) {

	_, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.EndRoomGame(s.client, req.GetRoomId(), messageID, ownerToken, "true")
	})
	if err != nil {
		return nil, err
	}

	return &pb.EndGameResponse{
		Result: true,
	}, nil
}
