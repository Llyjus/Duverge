package server

import (
	"context"
	"room/internal/metrics"

	"room/internal/service"
	pb "room/proto/gen"
	"time"
)

func (s *RoomServer) CreateRoom(
	ctx context.Context,
	req *pb.CreateRoomRequest,
) (*pb.CreateRoomResponse, error) {
	started := time.Now()
	defer func() {
		metrics.RequestDuration.WithLabelValues("room", "create_room", "total").Observe(time.Since(started).Seconds())
	}()

	var roomID string
	err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		var operationErr error
		roomID, operationErr = service.CreateRoom(s.client, req.GetUserId(), messageID, ownerToken)
		return operationErr
	})
	if err != nil {
		return nil, err
	}

	return &pb.CreateRoomResponse{
		RoomId: roomID,
	}, nil
}

func (s *RoomServer) JoinRoom(
	ctx context.Context,
	req *pb.JoinRoomRequest,
) (*pb.JoinRoomResponse, error) {

	err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.AddUserToRoom(s.client, req.GetRoomId(), req.GetUserId(), messageID, ownerToken)
	})
	if err != nil {
		return nil, err
	}

	return &pb.JoinRoomResponse{
		Result: true,
	}, nil
}

func (s *RoomServer) LeaveRoom(
	ctx context.Context,
	req *pb.LeaveRoomRequest,
) (*pb.LeaveRoomResponse, error) {

	err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.DeleteUserFromRoom(s.client, req.GetRoomId(), req.GetUserId(), messageID, ownerToken)
	})
	if err != nil {
		return nil, err
	}

	return &pb.LeaveRoomResponse{
		Result: true,
	}, nil
}

func (s *RoomServer) GetRoomInfo(
	ctx context.Context,
	req *pb.GetRoomInfoRequest,
) (*pb.GetRoomInfoResponse, error) {

	userIDs, err := service.GetRoomUsers(
		s.client,
		req.GetRoomId(),
	)
	if err != nil {
		return nil, err
	}

	return &pb.GetRoomInfoResponse{
		RoomId:  req.GetRoomId(),
		UserIds: userIDs,
	}, nil
}

func (s *RoomServer) SetPreparation(
	ctx context.Context,
	req *pb.SetPreparationRequest,
) (*pb.SetPreparationResponse, error) {

	err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.SetUserPreparation(s.client, req.GetRoomId(), req.GetUserId(), req.GetTargetStatus(), messageID, ownerToken)
	})
	if err != nil {
		return nil, err
	}

	return &pb.SetPreparationResponse{
		Status: req.GetTargetStatus(),
	}, nil
}

func (s *RoomServer) UserDisconnected(
	ctx context.Context,
	req *pb.UserDisconnectedRequest,
) (*pb.UserDisconnectedResponse, error) {
	err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.HandleDisconnect(ctx, s.client, req.GetUserId(), req.GetSessionId(), messageID, ownerToken)
	})
	if err != nil {
		return nil, err
	}
	return &pb.UserDisconnectedResponse{Result: true}, nil
}
