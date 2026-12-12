package instance_test

import (
	"context"
	"net"
	"testing"
	"time"

	"game/internal/instance"
	transportgrpc "game/internal/transport/grpc"
	gamepb "game/proto/gateway/gen"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func TestCompletionUsesGatewayBidirectionalStreamAndWaitsForAck(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	streams := transportgrpc.NewCompletionStreams()
	server := grpc.NewServer()
	gamepb.RegisterGameServiceServer(server, transportgrpc.NewGameHandler(nil, streams))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })

	connection, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stream, err := gamepb.NewGameServiceClient(connection).Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&gamepb.GatewayMessage{GatewayId: "gateway-test", ProtocolVersion: 1, Body: &gamepb.GatewayMessage_Heartbeat{Heartbeat: &gamepb.Heartbeat{Nonce: "hb-1", LeaseSeconds: 30}}}); err != nil {
		t.Fatal(err)
	}
	heartbeat, err := stream.Recv()
	if err != nil || heartbeat.GetHeartbeatResponse().GetNonce() != "hb-1" {
		t.Fatalf("heartbeat response=%v err=%v", heartbeat, err)
	}

	notified := make(chan struct {
		updated bool
		err     error
	}, 1)
	go func() {
		updated, err := streams.NotifyGameCompleted(ctx, instance.Completion{
			CompletionID: "completion-1", InstanceID: "instance-1", RoomID: "room-1", CompletedAt: time.UnixMilli(12345),
		})
		notified <- struct {
			updated bool
			err     error
		}{updated, err}
	}()
	completion, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if got := completion.GetGameCompleted(); got == nil || got.GetCompletionId() != "completion-1" || got.GetInstanceId() != "instance-1" || got.GetRoomId() != "room-1" || got.GetCompletedAtUnixMillis() != 12345 {
		t.Fatalf("unexpected GameCompleted event: %v", completion)
	}
	if err := stream.Send(&gamepb.GatewayMessage{GatewayId: "gateway-test", ProtocolVersion: 1, Body: &gamepb.GatewayMessage_GameCompletionAck{GameCompletionAck: &gamepb.GameCompletionAck{CompletionId: "completion-1", Handled: true, RoomUpdated: true}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-notified:
		if result.err != nil || !result.updated {
			t.Fatalf("completion notification=(%v,%v)", result.updated, result.err)
		}
	case <-ctx.Done():
		t.Fatal("Game did not complete after receiving Gateway ACK")
	}
}
