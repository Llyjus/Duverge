package integrationtest

import (
	"context"
	"testing"
	"time"

	gameclient "gateway/internal/client/game"
	"gateway/internal/client/retry"
	roomclient "gateway/internal/client/room"
	roompb "gateway/proto/room/gen"
	"google.golang.org/grpc"
)

// A real Game process must initiate completion without a test calling CompleteInstance.
func TestTimedMatchThroughGateway(t *testing.T) {
	addr := launchTimedGame(t, "300ms")
	peer := &startRoom{rollback: make(chan *roompb.EndGameRequest, 4)}
	roomsAddr := startGRPCListener(t, func(g *grpc.Server) { roompb.RegisterRoomServiceServer(g, peer) })
	rooms, err := roomclient.NewClientWithRetryPolicy(roomsAddr, retry.Policy{MaxAttempts: 1, Interval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer rooms.Close()
	games, err := gameclient.NewClient(addr, "timer-test", rooms, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer games.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	go games.Run(ctx)
	start := time.Now()
	if err := games.StartInstance(ctx, "room", "timed"); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-peer.rollback:
		if req.RoomId != "room" || req.GameInstanceId != "timed" || req.MessageId != "game-completion:timed" || req.CompletedAtUnixMillis < start.Add(300*time.Millisecond).UnixMilli() {
			t.Fatal("wrong completion", req)
		}
	case <-ctx.Done():
		t.Fatal("missing automatic completion")
	}
	select {
	case req := <-peer.rollback:
		t.Fatal("duplicate completion after ACK", req)
	case <-time.After(550 * time.Millisecond):
	}
}
