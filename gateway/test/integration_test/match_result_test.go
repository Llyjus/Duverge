package integrationtest

import (
	"context"
	gameclient "gateway/internal/client/game"
	"gateway/internal/client/retry"
	"gateway/internal/client/userdata"
	gamepb "gateway/proto/game/gen"
	roompb "gateway/proto/room/gen"
	pb "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sync/atomic"
	"testing"
	"time"
)

type resultSink struct {
	pb.UnimplementedUserDataServiceServer
	attempts atomic.Int32
}

func (s *resultSink) RecordMatchResult(_ context.Context, r *pb.MatchResultRequest) (*pb.MatchResultResponse, error) {
	if r.RoomType != "ranked" || r.WinnerTeamId != 1 || len(r.Players) != 2 || r.Players[1].Rank != 2 || r.Players[0].AccountId != "a" || r.CompletedAtUnixMillis != 12345 {
		return nil, status.Error(codes.InvalidArgument, "lost settlement fields")
	}
	if s.attempts.Add(1) == 1 {
		return nil, status.Error(codes.Unavailable, "temporary outage")
	}
	return &pb.MatchResultResponse{CompletionId: r.CompletionId}, nil
}

type replayGame struct {
	gamepb.UnimplementedGameServiceServer
	acks chan *gamepb.GameCompletionAck
}

func (g *replayGame) Connect(stream gamepb.GameService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	done := &gamepb.GameCompleted{CompletionId: "game-completion:i", InstanceId: "i", RoomId: "room", CompletedAtUnixMillis: 12345,
		Settlement: []byte(`{"completion_id":"game-completion:i","room_type":"ranked","game_mode":"solo","winner_team_id":1,"players":[{"user_id":"a","team_id":1,"rank":1},{"user_id":"b","team_id":2,"rank":2}]}`)}
	for range 2 {
		if err := stream.Send(&gamepb.GameMessage{Body: &gamepb.GameMessage_GameCompleted{GameCompleted: done}}); err != nil {
			return err
		}
		for {
			msg, err := stream.Recv()
			if err != nil {
				return err
			}
			if ack := msg.GetGameCompletionAck(); ack != nil {
				g.acks <- ack
				break
			}
		}
	}
	<-stream.Context().Done()
	return nil
}

type recordRoom struct{ calls atomic.Int32 }

func (r *recordRoom) EndGame(context.Context, *roompb.EndGameRequest) (*roompb.EndGameResponse, error) {
	r.calls.Add(1)
	return &roompb.EndGameResponse{Result: true}, nil
}
func TestPersistResultBeforeRoomCleanup(t *testing.T) {
	sink := &resultSink{}
	addr := startGRPCListener(t, func(s *grpc.Server) { pb.RegisterUserDataServiceServer(s, sink) })
	users, err := userdata.NewClientWithRetryPolicy(addr, retry.Policy{MaxAttempts: 1, Interval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer users.Close()
	server := &replayGame{acks: make(chan *gamepb.GameCompletionAck, 2)}
	games := startGRPCListener(t, func(s *grpc.Server) { gamepb.RegisterGameServiceServer(s, server) })
	rooms := &recordRoom{}
	client, err := gameclient.NewClient(games, "test", rooms, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.RecordMatchResult = users.RecordMatchResult
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	go client.Run(ctx)
	for i := range 2 {
		select {
		case ack := <-server.acks:
			if ack.Handled != (i == 1) || ack.Retryable != (i == 0) {
				t.Fatalf("attempt %d: %v", i, ack)
			}
		case <-ctx.Done():
			t.Fatal("missing ACK")
		}
	}
	if rooms.calls.Load() != 1 || sink.attempts.Load() != 2 {
		t.Fatalf("cleanup %d, saves %d", rooms.calls.Load(), sink.attempts.Load())
	}
}
