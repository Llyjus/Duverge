package instance_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"game/internal/scheduler"
)

func scheduleOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func scheduled(id string, seconds int, repeat bool) scheduler.Task {
	return scheduler.Task{ID: id, Type: "test", OwnerType: scheduler.Global, Interval: time.Duration(seconds) * time.Second, Recurring: repeat}
}
func at(second int) time.Time { return time.Unix(int64(second), 0).UTC() }

func TestScheduleHeap(t *testing.T) {
	s := scheduler.New()
	if _, ok := s.NextDeadline(); ok {
		t.Fatal("nonempty")
	}
	for _, task := range []scheduler.Task{scheduled("a", 0, false), scheduled("", 1, false), scheduled("a", -1, true), {ID: "a", Type: "x", OwnerType: scheduler.Player, Interval: 1}, {ID: "a", Type: "x", OwnerType: "unknown", Interval: 1}} {
		if s.Register(task, at(0)) != scheduler.ErrInvalid {
			t.Fatal(task)
		}
	}
	for _, task := range []scheduler.Task{scheduled("b", 2, true), scheduled("a", 4, false), scheduled("c", 1, false)} {
		scheduleOK(t, s.Register(task, at(0)))
	}
	if s.Register(scheduled("a", 1, false), at(0)) != scheduler.ErrDuplicate {
		t.Fatal("duplicate")
	}
	scheduleOK(t, s.Cancel("c"))
	if s.Cancel("c") != scheduler.ErrMissing || len(s.PopDue(at(1), 5)) != 0 || len(s.PopDue(at(2), 0)) != 0 {
		t.Fatal("unexpected pop")
	}
	events := s.PopDue(at(11), 3)
	if len(events) != 3 || events[0].ID != "b" || events[1].ID != "a" || events[2].ID != "b" || events[2].Due != at(4) {
		t.Fatal(events)
	}
	if len(s.PopDue(at(11), 10)) != 3 {
		t.Fatal("catch-up")
	}
	if d, _ := s.NextDeadline(); d != at(12) {
		t.Fatal(d)
	}
}

func TestScheduleProgress(t *testing.T) {
	s := scheduler.New()
	task := scheduled("a", 30, true)
	task.Payload = []byte("old")
	scheduleOK(t, s.Register(task, at(0)))
	task.Payload[0] = 'x'
	check := func(now int, p float64) {
		t.Helper()
		v, err := s.GetProgress("a", at(now))
		if err != nil || v != p {
			t.Fatal(v, err)
		}
	}
	check(15, .5)
	scheduleOK(t, s.UpdateInterval("a", 20*time.Second, at(15)))
	check(20, .75)
	scheduleOK(t, s.UpdateInterval("a", 40*time.Second, at(20)))
	scheduleOK(t, s.Pause("a", at(20)))
	if _, ok := s.NextDeadline(); ok {
		t.Fatal("paused in heap")
	}
	scheduleOK(t, s.UpdateInterval("a", 8*time.Second, at(80)))
	check(100, .75)
	raw, err := json.Marshal(s.Snapshot())
	scheduleOK(t, err)
	var snap scheduler.Snapshot
	scheduleOK(t, json.Unmarshal(raw, &snap))
	s, err = scheduler.Restore(snap)
	scheduleOK(t, err)
	snap[0].Payload[0] = 'z'
	check(200, .75)
	scheduleOK(t, s.Resume("a", at(200)))
	if s.UpdateInterval("a", 0, at(200)) != scheduler.ErrInvalid || s.UpdateInterval("a", 1, at(202)) != scheduler.ErrDue || s.Pause("a", at(202)) != scheduler.ErrDue {
		t.Fatal("due edit")
	}
	check(202, 1)
	events := s.PopDue(at(202), 5)
	if len(events) != 1 || events[0].BaseInterval != 30*time.Second || string(events[0].Payload) != "old" {
		t.Fatal(events)
	}
	check(202, 0)
	if _, err = scheduler.Restore(append(snap, snap...)); err != scheduler.ErrDuplicate {
		t.Fatal(err)
	}
}
func TestScheduleReschedule(t *testing.T) {
	s := scheduler.New()
	scheduleOK(t, s.Register(scheduled("a", 5, true), at(0)))
	scheduleOK(t, s.Reschedule("a", at(40), at(0)))
	scheduleOK(t, s.Pause("a", at(10)))
	scheduleOK(t, s.Resume("a", at(30)))
	if next, _ := s.NextDeadline(); next != at(60) {
		t.Fatal(next)
	}
	if len(s.PopDue(at(60), 1)) != 1 {
		t.Fatal("missed")
	}
	if next, _ := s.NextDeadline(); next != at(65) {
		t.Fatal(next)
	}
}
func TestScheduleOwnersAndScale(t *testing.T) {
	s := scheduler.New()
	for n := 0; n < 10000; n++ {
		task := scheduled(fmt.Sprintf("%05d", n), 1, false)
		task.OwnerType = scheduler.Player
		task.OwnerID = fmt.Sprint(n % 4)
		scheduleOK(t, s.Register(task, at(0)))
	}
	scheduleOK(t, s.Pause("00000", at(0)))
	task := scheduled("other", 2, false)
	task.OwnerType = scheduler.Character
	task.OwnerID = "0"
	scheduleOK(t, s.Register(task, at(0)))
	if len(s.GetTasksByOwner(scheduler.Player, "0")) != 2500 || s.CancelByOwner(scheduler.Player, "0") != 2500 {
		t.Fatal("owner index")
	}
	events := s.PopDue(at(1), 10000)
	if len(events) != 7500 || events[0].ID != "00001" || len(s.Snapshot()) != 1 {
		t.Fatal(len(events))
	}
}
