package server

import (
	"context"
	"errors"
	"room/internal/entity"
	"room/internal/metrics"
	"room/internal/operation"
	"strconv"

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
		roomID, operationErr = service.CreateConfiguredRoomWithEligibility(s.client, req.GetUserId(), entity.Options{Kind: req.RoomType, Mode: req.GameMode, Team: req.TeamId}, req.GetLeagueEligibleIds(), messageID, ownerToken, "")
		return operationErr
	})
	if errors.Is(err, entity.ErrLeagueEligibility) {
		return nil, status.Error(codes.PermissionDenied, err.Error())
	}
	if errors.Is(err, entity.ErrLobby) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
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
		return service.AddUserToTeamWithEligibility(s.client, req.RoomId, req.UserId, req.TeamId, req.GetLeagueEligibleIds(), req.GetInviterId(), messageID, ownerToken, "true")
	})
	if errors.Is(err, entity.ErrLeagueEligibility) {
		return nil, status.Error(codes.PermissionDenied, err.Error())
	}
	if errors.Is(err, entity.ErrLobby) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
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
	if errors.Is(err, entity.ErrLobby) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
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

	r, err := operation.GetRoom(s.client, req.RoomId)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return &pb.GetRoomInfoResponse{RoomId: req.RoomId}, nil
	}
	if r.Status == entity.Matched {
		active, e := operation.GetRoom(s.client, r.ActiveRoom)
		if e != nil {
			return nil, e
		}
		if active == nil || active.GameInstanceID != r.GameInstanceID {
			return nil, status.Error(codes.Aborted, "match changed")
		}
		r = active
	}
	r.Defaults()
	return &pb.GetRoomInfoResponse{RoomId: r.RoomID, UserIds: r.UserIDs, RoomType: r.Kind, GameMode: r.Mode, MaximumSize: int32(r.MaximumSize), Status: r.Status, HostId: r.HosterID, Prepared: r.Prepared, Swaps: r.Swaps, Invites: r.Invites, Teams: r.Teams, GameInstanceId: r.GameInstanceID}, nil
}

func (s *RoomServer) SetPreparation(
	ctx context.Context,
	req *pb.SetPreparationRequest,
) (*pb.SetPreparationResponse, error) {

	result, err := s.idempotencyService.Run(ctx, req.GetMessageId(), func(messageID, ownerToken string) error {
		return service.SetUserPreparation(s.client, req.GetRoomId(), req.GetUserId(), req.GetTargetStatus(), messageID, ownerToken, strconv.FormatBool(req.GetTargetStatus()))
	})
	if errors.Is(err, entity.ErrLobby) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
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

func (s *RoomServer) LobbyAction(ctx context.Context, r *pb.LobbyActionRequest) (*pb.LobbyActionResponse, error) {
	_, err := s.idempotencyService.Run(ctx, r.MessageId, func(id, token string) error {
		return operation.EditLobby(ctx, s.client, r.RoomId, func(room *entity.Room) error {
			return room.Action(r.UserId, r.Action, r.GameMode, r.TargetId, r.TeamId)
		}, id, token)
	})
	if errors.Is(err, entity.ErrLobby) {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	if err != nil {
		return nil, err
	}
	return &pb.LobbyActionResponse{Result: true}, nil
}
