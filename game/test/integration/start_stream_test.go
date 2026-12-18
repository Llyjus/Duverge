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

func TestStartInstanceStream(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	manager := instance.NewManager()
	streams := transportgrpc.NewCompletionStreams()
	server := grpc.NewServer()
	gamepb.RegisterGameServiceServer(server, transportgrpc.NewGameHandler(nil, streams, manager))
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

	control := func(room string, action gamepb.ControlAction) gamepb.InstanceState {
		t.Helper()
		err := stream.Send(&gamepb.GatewayMessage{GatewayId: "gateway-test", RequestId: "req", Body: &gamepb.GatewayMessage_GameControl{GameControl: &gamepb.GameControl{RoomId: room, InstanceId: "match", Action: action}}})
		if err != nil {
			t.Fatal(err)
		}
		m, err := stream.Recv()
		if err != nil || m.GetRequestId() != "req" || m.GetInstanceStatus().GetInstanceId() != "match" {
			t.Fatal(m, err)
		}
		return m.GetInstanceStatus().GetState()
	}
	for i := 0; i < 2; i++ {
		if control("r", gamepb.ControlAction_CONTROL_ACTION_START) != instance.StateRunning {
			t.Fatal("start failed")
		}
	}
	match, err := manager.GetInstance("match")
	if err != nil || match.RoomID() != "r" || manager.GetInstanceCount() != 1 {
		t.Fatal(match, err)
	}
	if control("other", gamepb.ControlAction_CONTROL_ACTION_START) != instance.StateFailed || control("other", gamepb.ControlAction_CONTROL_ACTION_STOP) != instance.StateFailed {
		t.Fatal("room conflict accepted")
	}
	if control("r", gamepb.ControlAction_CONTROL_ACTION_STOP) != instance.StateStopped || manager.GetInstanceCount() != 0 {
		t.Fatal("cleanup failed")
	}
}
