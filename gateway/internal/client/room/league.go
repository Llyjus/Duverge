package room

import (
	"context"
	pb "gateway/proto/room/gen"
	users "gateway/proto/userdata/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const leagueMinimumPoints = 3000

type ProgressReader interface {
	ResolvePlayerID(context.Context, string) (string, error)
	GetPlayerProgress(context.Context, string) (*users.PlayerProgressResponse, error)
}

// LeagueRooms attaches server-verified eligibility to the internal Room RPC.
// Room checks the current roster again in its watched transaction.
type LeagueRooms struct {
	*Client
	Progress ProgressReader
}

func (c LeagueRooms) check(ctx context.Context, account string) error {
	if c.Progress == nil {
		return status.Error(codes.Unavailable, "progress unavailable")
	}
	id, err := c.Progress.ResolvePlayerID(ctx, account)
	if err != nil {
		return status.Error(codes.Unavailable, "identity unavailable")
	}
	p, err := c.Progress.GetPlayerProgress(ctx, id)
	if err != nil || p == nil {
		return status.Error(codes.Unavailable, "progress unavailable")
	}
	if p.GetRankedPoints() < leagueMinimumPoints {
		return status.Error(codes.PermissionDenied, "league requires master tier")
	}
	return nil
}

func (c LeagueRooms) CreateRoom(ctx context.Context, in *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	req := proto.CloneOf(in)
	req.LeagueEligibleIds = nil
	if req.RoomType == "league" {
		if err := c.check(ctx, req.UserId); err != nil {
			return nil, err
		}
		req.LeagueEligibleIds = []string{req.UserId}
	}
	return c.Client.CreateRoom(ctx, req)
}

func (c LeagueRooms) JoinRoom(ctx context.Context, in *pb.JoinRoomRequest) (*pb.JoinRoomResponse, error) {
	req := proto.CloneOf(in)
	req.LeagueEligibleIds = nil
	info, err := c.GetRoomInfo(ctx, &pb.GetRoomInfoRequest{RoomId: req.RoomId})
	if err != nil {
		return nil, err
	}
	if info.GetRoomType() == "league" {
		if err := c.check(ctx, req.UserId); err != nil {
			return nil, err
		}
		req.LeagueEligibleIds = []string{req.UserId}
	}
	return c.Client.JoinRoom(ctx, req)
}

func (c LeagueRooms) StartGame(ctx context.Context, in *pb.StartGameRequest) (*pb.StartGameResponse, error) {
	req := proto.CloneOf(in)
	req.LeagueEligibleIds = nil
	info, err := c.GetRoomInfo(ctx, &pb.GetRoomInfoRequest{RoomId: req.RoomId})
	if err != nil {
		return nil, err
	}
	if info.GetRoomType() == "league" {
		if info.HostId != req.UserId {
			return nil, status.Error(codes.PermissionDenied, "host required")
		}
		for _, member := range info.UserIds {
			if err := c.check(ctx, member); err != nil {
				return nil, err
			}
			req.LeagueEligibleIds = append(req.LeagueEligibleIds, member)
		}
	}
	return c.Client.StartGame(ctx, req)
}
