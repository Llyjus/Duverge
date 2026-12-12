package instance_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	gameinstance "game/internal/instance"
)

func TestGameInstanceLifecycle(t *testing.T) {
	instance, err := gameinstance.NewGameInstance("match-1")
	if err != nil {
		t.Fatalf("NewGameInstance() error = %v", err)
	}
	if instance.GetID() != "match-1" {
		t.Fatalf("GetID() = %q, want match-1", instance.GetID())
	}
	if instance.GetState() != gameinstance.StateStarting {
		t.Fatalf("initial state = %v, want Starting", instance.GetState())
	}
	createdAt := instance.GetCreatedAt()
	if createdAt.IsZero() || instance.GetUpdatedAt().Before(createdAt) {
		t.Fatalf("invalid creation/update timestamps: created=%v updated=%v", createdAt, instance.GetUpdatedAt())
	}

	if err := instance.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if instance.GetState() != gameinstance.StateRunning {
		t.Fatalf("state after Start() = %v, want Running", instance.GetState())
	}
	if err := instance.Start(); err != nil {
		t.Fatalf("repeated Start() on running instance error = %v", err)
	}

	if err := instance.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if instance.GetState() != gameinstance.StateStopped {
		t.Fatalf("state after Stop() = %v, want Stopped", instance.GetState())
	}
	select {
	case <-instance.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("Stop() did not cancel the instance context")
	}
	if err := instance.Stop(); err != nil {
		t.Fatalf("repeated Stop() error = %v", err)
	}
	if err := instance.Start(); !errors.Is(err, gameinstance.ErrInvalidState) {
		t.Fatalf("Start() after Stop() error = %v, want ErrInvalidState", err)
	}
}

func TestNewGameInstanceRejectsEmptyID(t *testing.T) {
	if _, err := gameinstance.NewGameInstance("  "); !errors.Is(err, gameinstance.ErrInvalidInstanceID) {
		t.Fatalf("NewGameInstance(empty ID) error = %v, want ErrInvalidInstanceID", err)
	}
}

func TestGameInstanceExplicitCompletionIsIdempotentAndDoesNotInventRules(t *testing.T) {
	instance, err := gameinstance.NewGameInstanceForRoom("match-complete", "room-42")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := instance.Complete(); !errors.Is(err, gameinstance.ErrInvalidState) {
		t.Fatalf("Complete() before Start error=%v, want invalid state", err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	completion, first, err := instance.Complete()
	if err != nil || !first {
		t.Fatalf("Complete()=(%+v,%v,%v)", completion, first, err)
	}
	if completion.InstanceID != "match-complete" || completion.RoomID != "room-42" || completion.CompletionID == "" || completion.CompletedAt.IsZero() {
		t.Fatalf("completion metadata incomplete: %+v", completion)
	}
	if instance.GetState() != gameinstance.StateFinishing {
		t.Fatalf("state=%v, want Finishing", instance.GetState())
	}
	if err := instance.Stop(); !errors.Is(err, gameinstance.ErrCompletionPending) {
		t.Fatalf("Stop while finishing error=%v", err)
	}
	retry, first, err := instance.Complete()
	if err != nil || first || retry.CompletionID != completion.CompletionID || !retry.CompletedAt.Equal(completion.CompletedAt) {
		t.Fatalf("repeated Complete()=(%+v,%v,%v), want original event", retry, first, err)
	}
}

func TestGameInstanceCompletionRequiresRoomAssociation(t *testing.T) {
	instance, err := gameinstance.NewGameInstance("no-room")
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := instance.Complete(); !errors.Is(err, gameinstance.ErrInvalidCompletionTarget) {
		t.Fatalf("Complete() error=%v, want missing room association", err)
	}
	if instance.GetState() != gameinstance.StateRunning {
		t.Fatal("failed completion changed instance state")
	}
}

func TestGameInstanceConcurrentStartStopAndRead(t *testing.T) {
	instance, err := gameinstance.NewGameInstance("concurrent")
	if err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg sync.WaitGroup
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if n%2 == 0 {
				if err := instance.Start(); err != nil && !errors.Is(err, gameinstance.ErrInvalidState) {
					t.Errorf("Start() error = %v", err)
				}
			} else if err := instance.Stop(); err != nil {
				t.Errorf("Stop() error = %v", err)
			}
			_ = instance.GetID()
			_ = instance.GetState()
			_ = instance.GetCreatedAt()
			_ = instance.GetUpdatedAt()
			_ = instance.Context()
		}(n)
	}
	wg.Wait()
	if err := instance.Stop(); err != nil {
		t.Fatalf("final Stop() error = %v", err)
	}
	if instance.GetState() != gameinstance.StateStopped {
		t.Fatalf("final state = %v, want Stopped", instance.GetState())
	}
}
