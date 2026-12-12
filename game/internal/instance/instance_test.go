package instance

import (
	"errors"
	"testing"
	"time"
)

func TestGameInstanceLifecycle(t *testing.T) {
	instance, err := NewGameInstance("match-1")
	if err != nil {
		t.Fatalf("NewGameInstance() error = %v", err)
	}
	if instance.GetID() != "match-1" {
		t.Fatalf("GetID() = %q, want match-1", instance.GetID())
	}
	if instance.GetState() != StateStarting {
		t.Fatalf("initial state = %v, want Starting", instance.GetState())
	}
	createdAt := instance.GetCreatedAt()
	if createdAt.IsZero() || instance.GetUpdatedAt().Before(createdAt) {
		t.Fatalf("invalid creation/update timestamps: created=%v updated=%v", createdAt, instance.GetUpdatedAt())
	}

	if err := instance.Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if instance.GetState() != StateRunning {
		t.Fatalf("state after Start() = %v, want Running", instance.GetState())
	}
	if err := instance.Start(); err != nil {
		t.Fatalf("repeated Start() on running instance error = %v", err)
	}

	if err := instance.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if instance.GetState() != StateStopped {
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
	if err := instance.Start(); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("Start() after Stop() error = %v, want ErrInvalidState", err)
	}
}

func TestNewGameInstanceRejectsEmptyID(t *testing.T) {
	if _, err := NewGameInstance("  "); !errors.Is(err, ErrInvalidInstanceID) {
		t.Fatalf("NewGameInstance(empty ID) error = %v, want ErrInvalidInstanceID", err)
	}
}
