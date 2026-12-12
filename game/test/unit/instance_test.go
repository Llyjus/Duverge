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
