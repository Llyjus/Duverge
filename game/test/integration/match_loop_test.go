package instance_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"game/internal/config"
	"game/internal/instance"
	appserver "game/internal/server"
)

func TestMatchDeadlineRetryAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := &roomCompletionRecorder{err: errors.New("offline")}
		server := appserver.NewWithCompletionNotifier(config.Config{MatchDuration: time.Minute}, nil, recorder)
		manager := server.InstanceManager()
		start := time.Now()
		match, err := manager.CreateInstanceForRoom("match", "room")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
		update, err := match.Join("gw", "room", "u")
		if err != nil {
			t.Fatal(err)
		}
		var snapshot struct {
			End int64 `json:"ends_at_unix_ms"`
		}
		if json.Unmarshal(update.State, &snapshot) != nil || snapshot.End != start.Add(time.Minute).UnixMilli() {
			t.Fatalf("incorrect deadline: %s", update.State)
		}
		if _, err = manager.CreateInstanceForRoom("match", "room"); !errors.Is(err, instance.ErrInstanceExists) {
			t.Fatal("duplicate start", err)
		}
		time.Sleep(30*time.Second - time.Millisecond)
		synctest.Wait()
		if match.GetState() != instance.StateRunning || len(recorder.snapshot()) != 0 {
			t.Fatal("early completion")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if match.GetState() != instance.StateFinishing || len(recorder.snapshot()) != 1 || manager.GetInstanceCount() != 1 {
			t.Fatal("expected pending completion")
		}
		if _, err = match.Move("gw", "u", 1, "move", []byte(`{"dx":1}`)); err == nil {
			t.Fatal("late input accepted")
		}
		recorder.mu.Lock()
		recorder.err = nil
		recorder.mu.Unlock()
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if len(recorder.snapshot()) != 2 || recorder.snapshot()[0] != recorder.snapshot()[1] {
			t.Fatal("retry changed event", recorder.snapshot())
		}
		if match.GetState() != instance.StateFinished || manager.GetInstanceCount() != 0 {
			t.Fatal("not cleaned after ack")
		}
	})
}

func TestStopAndShutdownCancelMatchTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := &roomCompletionRecorder{}
		server := appserver.NewWithCompletionNotifier(config.Config{}, nil, recorder)
		m := server.InstanceManager()
		for _, id := range []string{"rollback", "active", "shutdown"} {
			if _, err := m.CreateInstanceForRoom(id, id); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.RemoveInstance("rollback"); err != nil {
			t.Fatal(err)
		}
		if err := server.CompleteInstance(context.Background(), "active"); err != nil {
			t.Fatal(err)
		}
		if err := m.StopAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if len(recorder.snapshot()) != 1 || recorder.snapshot()[0].InstanceID != "active" {
			t.Fatal("unexpected completion", recorder.snapshot())
		}
	})
}

func (r *roomCompletionRecorder) snapshot() []instance.Completion {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]instance.Completion(nil), r.events...)
}

func TestShutdownCancelsPendingRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := &roomCompletionRecorder{err: errors.New("offline")}
		m := appserver.NewWithCompletionNotifier(config.Config{MatchDuration: time.Second}, nil, recorder).InstanceManager()
		if _, err := m.CreateInstanceForRoom("pending", "r"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if err := m.StopAll(context.Background()); !errors.Is(err, instance.ErrCompletionPending) {
			t.Fatalf("missing pending completion warning: %v", err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(recorder.snapshot()) != 1 {
			t.Fatal("shutdown did not stop retries")
		}
	})
}
