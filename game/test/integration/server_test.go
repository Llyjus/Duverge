package instance_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"game/internal/config"
	"game/internal/instance"
	appserver "game/internal/server"
)

type roomCompletionRecorder struct {
	mu     sync.Mutex
	events []instance.Completion
	err    error
}

func (r *roomCompletionRecorder) NotifyGameCompleted(_ context.Context, completion instance.Completion) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, completion)
	return r.err == nil, r.err
}

func TestMainServerStopsInstancesWhenGRPCStartupFails(t *testing.T) {
	server := appserver.New(config.Config{
		Server: config.ServerConfig{
			GRPC: config.GRPCConfig{Host: "invalid host", Port: 26531},
		},
	}, nil)

	manager := server.InstanceManager()
	created, err := manager.CreateInstance("server-owned-instance")
	if err != nil {
		t.Fatalf("CreateInstance() error = %v", err)
	}
	if manager.GetInstanceCount() != 1 {
		t.Fatalf("instance count before Run() = %d, want 1", manager.GetInstanceCount())
	}

	if err := server.Run(context.Background()); err == nil {
		t.Fatal("Run() with invalid listener address succeeded, want error")
	}
	if created.GetState() != instance.StateStopped {
		t.Fatalf("instance state after server Run() = %v, want Stopped", created.GetState())
	}
	if _, err := manager.CreateInstance("after-shutdown"); !errors.Is(err, instance.ErrManagerClosed) {
		t.Fatalf("CreateInstance() after server shutdown error = %v, want ErrManagerClosed", err)
	}
}

func TestMainServerNotifiesRoomAndCleansUpOnlyAfterAcknowledgement(t *testing.T) {
	recorder := &roomCompletionRecorder{err: errors.New("Room unavailable")}
	server := appserver.NewWithCompletionNotifier(config.Config{}, nil, recorder)
	game, err := server.InstanceManager().CreateInstanceForRoom("game-instance-7", "room-42")
	if err != nil {
		t.Fatal(err)
	}

	if err := server.CompleteInstance(context.Background(), game.GetID()); err == nil {
		t.Fatal("completion succeeded while Room notification failed")
	}
	if game.GetState() != instance.StateFinishing || server.InstanceManager().GetInstanceCount() != 1 {
		t.Fatal("GameInstance was cleaned before Room acknowledgement")
	}

	recorder.mu.Lock()
	firstEvent := recorder.events[0]
	recorder.err = nil
	recorder.mu.Unlock()
	if err := server.CompleteInstance(context.Background(), game.GetID()); err != nil {
		t.Fatal(err)
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.events) != 2 || recorder.events[1].CompletionID != firstEvent.CompletionID || recorder.events[1].RoomID != "room-42" {
		t.Fatalf("completion events=%+v, expected retry with identical IDs", recorder.events)
	}
	if game.GetState() != instance.StateFinished || server.InstanceManager().GetInstanceCount() != 0 {
		t.Fatalf("completed GameInstance state=%v remaining=%d", game.GetState(), server.InstanceManager().GetInstanceCount())
	}
}

func TestCheckpointNeedsRedis(t *testing.T) {
	t.Setenv("GAME_REDIS_ADDR", "")
	s := appserver.New(config.Config{StateMode: "checkpoint"}, nil)
	if err := s.Run(t.Context()); err == nil || err.Error() != "checkpoint mode requires GAME_REDIS_ADDR" {
		t.Fatal(err)
	}
}
