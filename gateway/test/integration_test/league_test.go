package integrationtest

import (
	"context"
	"gateway/internal/client/room"
	pb "gateway/proto/room/gen"
	users "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"slices"
	"testing"
)

type rankedAccounts map[string]int32

func (r rankedAccounts) ResolvePlayerID(_ context.Context, a string) (string, error) { return a, nil }
func (r rankedAccounts) GetPlayerProgress(_ context.Context, a string) (*users.PlayerProgressResponse, error) {
	points, ok := r[a]
	if !ok {
		return nil, status.Error(codes.Unavailable, "offline")
	}
	return &users.PlayerProgressResponse{RankedPoints: points}, nil
}

type leagueRoomServer struct {
	pb.UnimplementedRoomServiceServer
}

func (leagueRoomServer) GetRoomInfo(_ context.Context, r *pb.GetRoomInfoRequest) (*pb.GetRoomInfoResponse, error) {
	return &pb.GetRoomInfoResponse{RoomType: r.RoomId, HostId: "a", UserIds: []string{"a", "b"}}, nil
}
func (leagueRoomServer) CreateRoom(_ context.Context, r *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	if !slices.Equal(r.LeagueEligibleIds, []string{"a"}) {
		return nil, status.Error(codes.Internal, "unexpected proof")
	}
	return &pb.CreateRoomResponse{RoomId: "league"}, nil
}
func (leagueRoomServer) JoinRoom(_ context.Context, r *pb.JoinRoomRequest) (*pb.JoinRoomResponse, error) {
	if !slices.Equal(r.LeagueEligibleIds, []string{"b"}) {
		return nil, status.Error(codes.Internal, "unexpected proof")
	}
	return &pb.JoinRoomResponse{Result: true}, nil
}
func (leagueRoomServer) StartGame(_ context.Context, r *pb.StartGameRequest) (*pb.StartGameResponse, error) {
	if r.RoomId == "league" && !slices.Equal(r.LeagueEligibleIds, []string{"a", "b"}) || r.RoomId == "match" && len(r.LeagueEligibleIds) != 0 {
		return nil, status.Error(codes.Internal, "unexpected proof")
	}
	return &pb.StartGameResponse{Result: true}, nil
}
func TestLeagueQualification(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) { pb.RegisterRoomServiceServer(s, leagueRoomServer{}) })
	client, err := room.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	points := rankedAccounts{"a": 2999, "b": 2999}
	rooms := room.LeagueRooms{Client: client, Progress: points}
	ctx := t.Context()
	create := &pb.CreateRoomRequest{RoomType: "league", UserId: "a", LeagueEligibleIds: []string{"a"}}
	if _, err := rooms.CreateRoom(ctx, create); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	points["a"] = 3000
	if _, err := rooms.CreateRoom(ctx, create); err != nil {
		t.Fatal(err)
	}
	join := &pb.JoinRoomRequest{UserId: "b", RoomId: "league"}
	if _, err := rooms.JoinRoom(ctx, join); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	start := &pb.StartGameRequest{UserId: "a", RoomId: "league"}
	if _, err := rooms.StartGame(ctx, start); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	points["b"] = 3001
	if _, err := rooms.JoinRoom(ctx, join); err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.StartGame(ctx, start); err != nil {
		t.Fatal(err)
	}
	delete(points, "b")
	if _, err := rooms.StartGame(ctx, start); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
	start.RoomId = "match"
	if _, err := rooms.StartGame(ctx, start); err != nil {
		t.Fatal(err)
	}
}
