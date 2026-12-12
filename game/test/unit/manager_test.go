package instance_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gameinstance "game/internal/instance"
)

type completionNotifierFunc func(context.Context, gameinstance.Completion) (bool, error)

func (f completionNotifierFunc) NotifyGameCompleted(ctx context.Context, completion gameinstance.Completion) (bool, error) {
	return f(ctx, completion)
}

func TestManagerCreateGetRemove(t *testing.T) {
	manager := gameinstance.NewManager()
	created, err := manager.CreateInstance("match-1")
	if err != nil {
		t.Fatalf("CreateInstance() error = %v", err)
	}
	if created.GetState() != gameinstance.StateRunning {
		t.Fatalf("created instance state = %v, want Running", created.GetState())
	}
	if _, err := manager.CreateInstance("match-1"); !errors.Is(err, gameinstance.ErrInstanceExists) {
		t.Fatalf("duplicate CreateInstance() error = %v, want ErrInstanceExists", err)
	}

	got, err := manager.GetInstance("match-1")
	if err != nil || got != created {
		t.Fatalf("GetInstance() = (%p, %v), want (%p, nil)", got, err, created)
	}
	if _, err := manager.GetInstance("missing"); !errors.Is(err, gameinstance.ErrInstanceNotFound) {
		t.Fatalf("GetInstance(missing) error = %v, want ErrInstanceNotFound", err)
	}

	if err := manager.RemoveInstance("match-1"); err != nil {
		t.Fatalf("RemoveInstance() error = %v", err)
	}
	if created.GetState() != gameinstance.StateStopped {
		t.Fatalf("removed instance state = %v, want Stopped", created.GetState())
	}
	if manager.GetInstanceCount() != 0 {
		t.Fatalf("GetInstanceCount() = %d, want 0", manager.GetInstanceCount())
	}
	if err := manager.RemoveInstance("match-1"); !errors.Is(err, gameinstance.ErrInstanceNotFound) {
		t.Fatalf("repeated RemoveInstance() error = %v, want ErrInstanceNotFound", err)
	}
}

func TestManagerRejectsInvalidInstanceID(t *testing.T) {
	manager := gameinstance.NewManager()
	if _, err := manager.CreateInstance(" \t "); !errors.Is(err, gameinstance.ErrInvalidInstanceID) {
		t.Fatalf("CreateInstance(empty ID) error = %v, want ErrInvalidInstanceID", err)
	}
	if manager.GetInstanceCount() != 0 {
		t.Fatalf("GetInstanceCount() after invalid create = %d, want 0", manager.GetInstanceCount())
	}
}

func TestManagerListCountAndStopAll(t *testing.T) {
	manager := gameinstance.NewManager()
	first, err := manager.CreateInstance("match-b")
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.CreateInstance("match-a")
	if err != nil {
		t.Fatal(err)
	}
	if manager.GetInstanceCount() != 2 {
		t.Fatalf("GetInstanceCount() = %d, want 2", manager.GetInstanceCount())
	}
	list := manager.ListInstances()
	if len(list) != 2 || list[0].ID != "match-a" || list[1].ID != "match-b" {
		t.Fatalf("ListInstances() = %#v, want sorted snapshots of both instances", list)
	}
	list[0].ID = "changed"
	if second.GetID() != "match-a" {
		t.Fatal("ListInstances() exposed mutable manager state")
	}

	if err := manager.StopAll(context.Background()); err != nil {
		t.Fatalf("StopAll() error = %v", err)
	}
	if first.GetState() != gameinstance.StateStopped || second.GetState() != gameinstance.StateStopped {
		t.Fatalf("StopAll() states = %v, %v; want both Stopped", first.GetState(), second.GetState())
	}
	if _, err := manager.CreateInstance("match-c"); !errors.Is(err, gameinstance.ErrManagerClosed) {
		t.Fatalf("CreateInstance() after StopAll error = %v, want ErrManagerClosed", err)
	}
	if err := manager.StopAll(context.Background()); err != nil {
		t.Fatalf("repeated StopAll() error = %v", err)
	}
}

func TestManagerConcurrentOperations(t *testing.T) {
	manager := gameinstance.NewManager()
	const workers = 12
	const iterations = 100
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		worker := worker
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < iterations; n++ {
				id := fmt.Sprintf("worker-%d-instance-%d", worker, n)
				instance, err := manager.CreateInstance(id)
				if err != nil {
					t.Errorf("CreateInstance(%q): %v", id, err)
					continue
				}
				if _, err := manager.GetInstance(id); err != nil {
					t.Errorf("GetInstance(%q): %v", id, err)
				}
				_ = manager.ListInstances()
				_ = manager.GetInstanceCount()
				if err := manager.RemoveInstance(id); err != nil {
					t.Errorf("RemoveInstance(%q): %v", id, err)
				}
				if instance.GetState() != gameinstance.StateStopped {
					t.Errorf("instance %q state after remove = %v, want Stopped", id, instance.GetState())
				}
			}
		}()
	}
	wg.Wait()
	if got := manager.GetInstanceCount(); got != 0 {
		t.Fatalf("instance count after concurrent create/remove = %d, want 0", got)
	}
}

func TestManagerConcurrentDuplicateCreation(t *testing.T) {
	manager := gameinstance.NewManager()
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := manager.CreateInstance("same-id")
			if err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
				return
			}
			if !errors.Is(err, gameinstance.ErrInstanceExists) {
				t.Errorf("CreateInstance(same-id) error = %v, want ErrInstanceExists", err)
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful creations for same ID = %d, want 1", successes)
	}
}

func TestManagerConcurrentRemoveSameInstance(t *testing.T) {
	manager := gameinstance.NewManager()
	instance, err := manager.CreateInstance("shared-id")
	if err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg sync.WaitGroup
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := manager.RemoveInstance("shared-id")
			if err != nil && !errors.Is(err, gameinstance.ErrInstanceNotFound) {
				t.Errorf("RemoveInstance(shared-id) error = %v", err)
			}
		}()
	}
	wg.Wait()
	if instance.GetState() != gameinstance.StateStopped {
		t.Fatalf("instance state after concurrent removes = %v, want Stopped", instance.GetState())
	}
	if manager.GetInstanceCount() != 0 {
		t.Fatalf("GetInstanceCount() after concurrent removes = %d, want 0", manager.GetInstanceCount())
	}
}

func TestManagerConcurrentCreateAndStopAll(t *testing.T) {
	manager := gameinstance.NewManager()
	const workers = 24
	created := make(chan *gameinstance.GameInstance, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for n := 0; n < workers; n++ {
		n := n
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			instance, err := manager.CreateInstance(fmt.Sprintf("parallel-%d", n))
			if err == nil {
				created <- instance
				return
			}
			if !errors.Is(err, gameinstance.ErrManagerClosed) {
				t.Errorf("CreateInstance() during StopAll error = %v", err)
			}
		}()
	}
	close(start)
	if err := manager.StopAll(context.Background()); err != nil {
		t.Fatalf("StopAll() error = %v", err)
	}
	wg.Wait()
	close(created)
	for instance := range created {
		if instance.GetState() != gameinstance.StateStopped {
			t.Errorf("created instance %q remained in state %v after StopAll", instance.GetID(), instance.GetState())
		}
	}
}

func TestManagerCompletionRetriesNotificationBeforeCleanup(t *testing.T) {
	manager := gameinstance.NewManager()
	instance, err := manager.CreateInstanceForRoom("game-1", "room-1")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	notifier := completionNotifierFunc(func(_ context.Context, completion gameinstance.Completion) (bool, error) {
		if completion.RoomID != "room-1" || completion.InstanceID != "game-1" || completion.CompletionID == "" {
			t.Fatalf("bad completion: %+v", completion)
		}
		if calls.Add(1) == 1 {
			return false, errors.New("Room unavailable")
		}
		return true, nil
	})
	first, accepted, err := manager.CompleteInstance(context.Background(), "game-1", notifier)
	if err == nil || accepted {
		t.Fatalf("first completion=(%+v,%v,%v), want notification failure", first, accepted, err)
	}
	if instance.GetState() != gameinstance.StateFinishing || manager.GetInstanceCount() != 1 {
		t.Fatal("instance was cleaned before Room acknowledged completion")
	}
	second, accepted, err := manager.CompleteInstance(context.Background(), "game-1", notifier)
	if err != nil || !accepted || second.CompletionID != first.CompletionID || calls.Load() != 2 {
		t.Fatalf("retry=(%+v,%v,%v), calls=%d", second, accepted, err, calls.Load())
	}
	if instance.GetState() != gameinstance.StateFinished || !errors.Is(instance.Context().Err(), context.Canceled) || manager.GetInstanceCount() != 0 {
		t.Fatalf("cleanup state=%v context=%v count=%d", instance.GetState(), instance.Context().Err(), manager.GetInstanceCount())
	}
	if _, _, err := manager.CompleteInstance(context.Background(), "game-1", notifier); !errors.Is(err, gameinstance.ErrInstanceNotFound) {
		t.Fatalf("completion after cleanup error=%v", err)
	}
}

func TestManagerConcurrentCompletionOnlyNotifiesOnce(t *testing.T) {
	manager := gameinstance.NewManager()
	if _, err := manager.CreateInstanceForRoom("parallel-game", "parallel-room"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	notifier := completionNotifierFunc(func(context.Context, gameinstance.Completion) (bool, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return true, nil
	})
	const callers = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, _, err := manager.CompleteInstance(context.Background(), "parallel-game", notifier); err != nil && !errors.Is(err, gameinstance.ErrInstanceNotFound) {
				t.Errorf("CompleteInstance() error=%v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if calls.Load() != 1 || manager.GetInstanceCount() != 0 {
		t.Fatalf("notify calls=%d remaining instances=%d", calls.Load(), manager.GetInstanceCount())
	}
}

func TestManagerCleansUpAfterRoomAcknowledgesStaleInstance(t *testing.T) {
	manager := gameinstance.NewManager()
	instance, err := manager.CreateInstanceForRoom("old-instance", "room-1")
	if err != nil {
		t.Fatal(err)
	}
	completion, accepted, err := manager.CompleteInstance(context.Background(), instance.GetID(), completionNotifierFunc(
		func(_ context.Context, event gameinstance.Completion) (bool, error) {
			if event.InstanceID != "old-instance" || event.RoomID != "room-1" {
				t.Fatalf("completion=%+v", event)
			}
			return false, nil // Room confirmed this completion is stale.
		},
	))
	if err != nil || accepted {
		t.Fatalf("CompleteInstance()=(%+v,%v,%v), want acknowledged stale event", completion, accepted, err)
	}
	if instance.GetState() != gameinstance.StateFinished || manager.GetInstanceCount() != 0 {
		t.Fatal("stale GameInstance was retained after Room definitively rejected its ownership")
	}
}

func TestManagerStopAllStopsInstancesWhenContextExpires(t *testing.T) {
	manager := gameinstance.NewManager()
	first, err := manager.CreateInstance("one")
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.CreateInstance("two")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = manager.StopAll(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("StopAll(canceled context) error = %v, want context.Canceled", err)
	}
	if first.GetState() != gameinstance.StateStopped || second.GetState() != gameinstance.StateStopped {
		t.Fatalf("StopAll() states = %v, %v; want both Stopped", first.GetState(), second.GetState())
	}
}
