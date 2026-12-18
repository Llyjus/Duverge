package instance

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"game/internal/scheduler"
)

// Queue a wake before starting the loop so both startup and a pending schedule
// edit encounter an explicit completion whose caller still owns the retry.
func TestExplicitCompletionWaitsForDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := make(chan time.Time, 2)
		first := true
		m := NewTimedManager(time.Minute, func(context.Context, string) error {
			attempts <- time.Now()
			if first {
				first = false
				return errors.New("offline")
			}
			return nil
		})
		i, err := NewGameInstanceForRoom("match", "room")
		if err != nil {
			t.Fatal(err)
		}
		defer i.cancel()
		i.deadline = time.Now().Add(m.duration)
		i.initSchedule(nil)
		if err := i.Start(); err != nil {
			t.Fatal(err)
		}
		if err := i.RegisterTask(scheduler.Task{ID: "wake", Type: "work", OwnerType: scheduler.Global, Interval: time.Second}); err != nil {
			t.Fatal(err)
		}
		event, _, err := i.Complete()
		if err != nil {
			t.Fatal(err)
		}
		m.loops.Add(1)
		go m.runMatch(i, false)
		synctest.Wait()
		time.Sleep(time.Minute - time.Millisecond)
		synctest.Wait()
		if len(attempts) != 0 {
			t.Fatalf("early background delivery count=%d", len(attempts))
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(attempts) != 1 || !(<-attempts).Equal(i.deadline) {
			t.Fatalf("missing deadline delivery count=%d", len(attempts))
		}
		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		if len(attempts) != 1 || (<-attempts).Sub(i.deadline) != 250*time.Millisecond {
			t.Fatalf("retry times count=%d", len(attempts))
		}
		if got, started, err := i.Complete(); err != nil || started || got != event {
			t.Fatalf("event changed %v %v %v", got, started, err)
		}
	})
}
