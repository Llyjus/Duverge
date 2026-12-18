package instance_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"game/internal/instance"
	"game/internal/scheduler"
)

func TestMatchSchedules(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := instance.NewTimedManager(12*time.Second, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		a, err := m.CreateInstanceForRoom("a", "r")
		if err != nil {
			t.Fatal(err)
		}
		b, err := m.CreateInstanceForRoom("b", "s")
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for n := 1; n <= 4; n++ {
			id := fmt.Sprint(n)
			if err := a.RegisterTask(scheduler.Task{ID: id, Type: "tick", OwnerType: scheduler.Player, OwnerID: id, Interval: time.Duration(n) * time.Second, Recurring: true}); err != nil {
				t.Fatal(err)
			}
		}
		task := scheduler.Task{ID: "1", Type: "once", OwnerType: scheduler.Global, Interval: 11 * time.Second}
		if err = b.RegisterTask(task); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(time.Second)
		if err = b.Reschedule("1", time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if r, _ := b.TaskResult("1"); r.Count != 1 {
			t.Fatal(r)
		}
		if err = m.RemoveInstance("b"); err != nil {
			t.Fatal(err)
		}
		if b.RegisterTask(task) != instance.ErrInvalidState {
			t.Fatal("stopped")
		}
		time.Sleep(9 * time.Second)
		synctest.Wait()
		for n := 1; n <= 4; n++ {
			if r, _ := a.TaskResult(fmt.Sprint(n)); r.Count != uint64(11/n) {
				t.Fatal(n, r)
			}
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if r, _ := a.TaskResult("1"); r.Count != 11 || a.GetState() != instance.StateFinishing {
			t.Fatal(r, a.GetState())
		}
	})
}
func TestTaskRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failed := false
		m := instance.NewTimedManagerWithHandler(time.Minute, func(context.Context, string) error { return nil }, func(task scheduler.Task, prev instance.TaskResult) ([]byte, error) {
			if task.ID == "b" && !failed {
				failed = true
				return nil, errors.New("retry")
			}
			return []byte(task.ID), nil
		})
		defer m.StopAll(context.Background())
		i, err := m.CreateInstanceForRoom("i", "r")
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "b"} {
			if err = i.RegisterTask(scheduler.Task{ID: id, OwnerType: scheduler.Global, Type: "once", Interval: time.Second}); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		if _, ok := i.TaskResult("a"); ok || !failed {
			t.Fatal("partial result")
		}
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		for _, id := range []string{"a", "b"} {
			if r, _ := i.TaskResult(id); r.Count != 1 || string(r.Data) != id {
				t.Fatal(r)
			}
		}
	})
}

func TestPauseAndOwnerCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := instance.NewTimedManager(time.Minute, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		i, err := m.CreateInstanceForRoom("paused", "room")
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "b"} {
			if err = i.RegisterTask(scheduler.Task{ID: id, Type: "test", OwnerType: scheduler.Player, OwnerID: id, Interval: 4 * time.Second, Recurring: true}); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		if err = i.Pause("a"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if err = i.UpdateInterval("a", 2*time.Second); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if p, err := i.GetProgress("a"); err != nil || p != .5 {
			t.Fatal(p, err)
		}
		if _, ok := i.TaskResult("a"); ok {
			t.Fatal("paused task ran")
		}
		if r, _ := i.TaskResult("b"); r.Count != 2 {
			t.Fatal(r)
		}
		if err = i.Resume("a"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if r, _ := i.TaskResult("a"); r.Count != 1 {
			t.Fatal(r)
		}
		if n, err := i.CancelByOwner(scheduler.Player, "a"); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if len(i.GetTasksByOwner(scheduler.Player, "a")) != 0 {
			t.Fatal("owner not cleared")
		}
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if r, _ := i.TaskResult("a"); r.Count != 1 {
			t.Fatal(r)
		}
		if r, _ := i.TaskResult("b"); r.Count != 3 {
			t.Fatal(r)
		}
		if err = m.RemoveInstance("paused"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * time.Second)
		synctest.Wait()
		if r, _ := i.TaskResult("b"); r.Count != 3 {
			t.Fatal(r)
		}
	})
}
