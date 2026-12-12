package instance

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestManagerCreateGetRemove(t *testing.T) {
	manager := NewManager()
	created, err := manager.CreateInstance("match-1")
	if err != nil {
		t.Fatalf("CreateInstance() error = %v", err)
	}
	if created.GetState() != StateRunning {
		t.Fatalf("created instance state = %v, want Running", created.GetState())
	}
	if _, err := manager.CreateInstance("match-1"); !errors.Is(err, ErrInstanceExists) {
		t.Fatalf("duplicate CreateInstance() error = %v, want ErrInstanceExists", err)
	}

	got, err := manager.GetInstance("match-1")
	if err != nil || got != created {
		t.Fatalf("GetInstance() = (%p, %v), want (%p, nil)", got, err, created)
	}
	if _, err := manager.GetInstance("missing"); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("GetInstance(missing) error = %v, want ErrInstanceNotFound", err)
	}

	if err := manager.RemoveInstance("match-1"); err != nil {
		t.Fatalf("RemoveInstance() error = %v", err)
	}
	if created.GetState() != StateStopped {
		t.Fatalf("removed instance state = %v, want Stopped", created.GetState())
	}
	if manager.GetInstanceCount() != 0 {
		t.Fatalf("GetInstanceCount() = %d, want 0", manager.GetInstanceCount())
	}
	if err := manager.RemoveInstance("match-1"); !errors.Is(err, ErrInstanceNotFound) {
		t.Fatalf("repeated RemoveInstance() error = %v, want ErrInstanceNotFound", err)
	}
}

func TestManagerListCountAndStopAll(t *testing.T) {
	manager := NewManager()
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
	if first.GetState() != StateStopped || second.GetState() != StateStopped {
		t.Fatalf("StopAll() states = %v, %v; want both Stopped", first.GetState(), second.GetState())
	}
	if _, err := manager.CreateInstance("match-c"); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("CreateInstance() after StopAll error = %v, want ErrManagerClosed", err)
	}
	if err := manager.StopAll(context.Background()); err != nil {
		t.Fatalf("repeated StopAll() error = %v", err)
	}
}

func TestManagerConcurrentOperations(t *testing.T) {
	manager := NewManager()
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
				if instance.GetState() != StateStopped {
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
	manager := NewManager()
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
			if !errors.Is(err, ErrInstanceExists) {
				t.Errorf("CreateInstance(same-id) error = %v, want ErrInstanceExists", err)
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful creations for same ID = %d, want 1", successes)
	}
}

func TestManagerStopAllStopsInstancesWhenContextExpires(t *testing.T) {
	manager := NewManager()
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
	if first.GetState() != StateStopped || second.GetState() != StateStopped {
		t.Fatalf("StopAll() states = %v, %v; want both Stopped", first.GetState(), second.GetState())
	}
}
