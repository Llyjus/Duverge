package integrationtest

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	gameclient "gateway/internal/client/game"
	"gateway/internal/client/retry"
	roomclient "gateway/internal/client/room"
	gamepb "gateway/proto/game/gen"
	roompb "gateway/proto/room/gen"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type completionRoom struct {
	roompb.UnimplementedRoomServiceServer
	calls   atomic.Int32
	request chan *roompb.EndGameRequest
}

func (s *completionRoom) EndGame(_ context.Context, req *roompb.EndGameRequest) (*roompb.EndGameResponse, error) {
	s.request <- req
	if s.calls.Add(1) == 1 {
		return nil, status.Error(codes.Unavailable, "temporary failure")
	}
	return &roompb.EndGameResponse{Result: true}, nil
}

type completionGame struct {
	gamepb.UnimplementedGameServiceServer
	ack chan *gamepb.GameCompletionAck
}

func (s *completionGame) Connect(stream gamepb.GameService_ConnectServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	} // Gateway's initial heartbeat.
	if err := stream.Send(&gamepb.GameMessage{Body: &gamepb.GameMessage_GameCompleted{GameCompleted: &gamepb.GameCompleted{
		CompletionId: "completion-1", InstanceId: "instance-1", RoomId: "room-1", CompletedAtUnixMillis: 12345,
	}}}); err != nil {
		return err
	}
	for {
		message, err := stream.Recv()
		if err != nil {
			return err
		}
		if ack := message.GetGameCompletionAck(); ack != nil {
			s.ack <- ack
			return nil
		}
	}
}

func startGRPCListener(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	return listener.Addr().String()
}

func TestGameCompletionFlowsThroughGatewayStreamToRoomWithRetry(t *testing.T) {
	roomServer := &completionRoom{request: make(chan *roompb.EndGameRequest, 2)}
	roomAddress := startGRPCListener(t, func(server *grpc.Server) { roompb.RegisterRoomServiceServer(server, roomServer) })
	rooms, err := roomclient.NewClientWithRetryPolicy(roomAddress, retry.Policy{MaxAttempts: 3, Interval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rooms.Close)

	gameServer := &completionGame{ack: make(chan *gamepb.GameCompletionAck, 1)}
	gameAddress := startGRPCListener(t, func(server *grpc.Server) { gamepb.RegisterGameServiceServer(server, gameServer) })
	client, err := gameclient.NewClient(gameAddress, "gateway-test", rooms, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- client.Run(ctx) }()
	select {
	case ack := <-gameServer.ack:
		if !ack.GetHandled() || !ack.GetRoomUpdated() || ack.GetCompletionId() != "completion-1" {
			t.Fatalf("unexpected completion ack: %+v", ack)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for completion acknowledgement")
	}
	select {
	case first := <-roomServer.request:
		second := <-roomServer.request
		if first.GetRoomId() != "room-1" || first.GetGameInstanceId() != "instance-1" || first.GetMessageId() != "completion-1" || first.GetCompletedAtUnixMillis() != 12345 ||
			second.GetRoomId() != first.GetRoomId() || second.GetGameInstanceId() != first.GetGameInstanceId() || second.GetMessageId() != first.GetMessageId() || second.GetCompletedAtUnixMillis() != first.GetCompletedAtUnixMillis() {
			t.Fatalf("Room completion retry changed request identity: first=%+v second=%+v", first, second)
		}
	case <-time.After(time.Second):
		t.Fatal("Room EndGame was not called")
	}
	if got := roomServer.calls.Load(); got != 2 {
		t.Fatalf("Room EndGame attempts=%d, want 2", got)
	}
	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("Run returned error after cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Game stream client did not stop after cancellation")
	}
}
