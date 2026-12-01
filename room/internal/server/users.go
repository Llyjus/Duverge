package server

import (
	"context"
	"strconv"
	"room/internal/metrics"

	"room/internal/service"
	pb "room/proto/gen"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
	result, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		var operationErr error
		roomID, operationErr = service.CreateRoom(s.client, req.GetUserId(), messageID, ownerToken, "")
		return operationErr
	})
	if err != nil {
		return nil, err
	}

	if roomID == "" {
		roomID = string(result)
	}
	return &pb.CreateRoomResponse{RoomId: roomID}, nil
}

func (s *RoomServer) JoinRoom(
	ctx context.Context,
	req *pb.JoinRoomRequest,
) (*pb.JoinRoomResponse, error) {

	_, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.AddUserToRoom(s.client, req.GetRoomId(), req.GetUserId(), messageID, ownerToken, "true")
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

	_, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.DeleteUserFromRoom(s.client, req.GetRoomId(), req.GetUserId(), messageID, ownerToken, "true")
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

	result, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.SetUserPreparation(s.client, req.GetRoomId(), req.GetUserId(), req.GetTargetStatus(), messageID, ownerToken, strconv.FormatBool(req.GetTargetStatus()))
	})
	if err != nil {
		return nil, err
	}

	value, err := strconv.ParseBool(string(result))
	if err != nil {
		return nil, status.Error(codes.Unavailable, "invalid persisted preparation response")
	}
	return &pb.SetPreparationResponse{Status: value}, nil
}

func (s *RoomServer) UserDisconnected(
	ctx context.Context,
	req *pb.UserDisconnectedRequest,
) (*pb.UserDisconnectedResponse, error) {
	_, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.HandleDisconnect(ctx, s.client, req.GetUserId(), req.GetSessionId(), messageID, ownerToken, "true")
	})
	if err != nil {
		return nil, err
	}
	return &pb.UserDisconnectedResponse{Result: true}, nil
}
