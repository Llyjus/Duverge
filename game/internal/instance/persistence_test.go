package instance

import (
	"context"
	"encoding/json"
	"game/internal/scheduler"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"time"
)

func TestRestoreSnapshotAndOutbox(t *testing.T) {
	ctx := context.Background()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	pending := make(chan Completion, 1)
	load := func() *Manager {
		m := NewTimedManager(time.Minute, func(ctx context.Context, id string) error {
			<-ctx.Done()
			return ctx.Err()
		})
		if err := m.Recover(ctx, db); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := load()
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = i.Join("g", "r", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err = i.Move("g", "a", 1, "move", []byte(`{"dx":1}`)); err != nil {
		t.Fatal(err)
	}
	m.StopAll(ctx)
	m = load()
	restored, err := m.GetInstance("i")
	if err != nil || restored.endsAtMillis() != i.endsAtMillis() || restored.players["a"].X != 1 || restored.revision != 2 {
		t.Fatal("lost state", err)
	}
	if _, err = restored.Move("g", "a", 1, "move", []byte(`{"dx":1}`)); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err = restored.Move("g", "a", 2, "move", []byte(`{"dx":1}`)); err != nil {
		t.Fatal(err)
	}
	event, _, err := restored.Complete()
	if err != nil {
		t.Fatal(err)
	}
	m.StopAll(ctx)
	cache.Set("room:r", `{"status":"waiting"}`)
	var replay *Manager
	replay = NewTimedManager(time.Minute, func(ctx context.Context, id string) error {
		_, _, err := replay.CompleteInstance(ctx, id, recordCompletion{pending})
		return err
	})
	if err = replay.Recover(ctx, db); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-pending:
		if got != event {
			t.Fatal(got, event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no replay")
	}
	replay.loops.Wait()
	if cache.Exists("game_match:i") || replay.GetInstanceCount() != 0 {
		t.Fatal("ACK did not remove pending match")
	}
}

type recordCompletion struct{ ch chan Completion }

func (r recordCompletion) NotifyGameCompleted(_ context.Context, c Completion) (bool, error) {
	r.ch <- c
	return true, nil
}

func TestStaleMatchCannotAcknowledgeMoveOrReplaceNewGame(t *testing.T) {
	ctx := context.Background()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	m := NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	defer m.StopAll(ctx)
	if err := m.Recover(ctx, db); err != nil {
		t.Fatal(err)
	}
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = i.Join("gw", "r", "u"); err != nil {
		t.Fatal(err)
	}
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"new"}`)
	if _, err = i.Move("gw", "u", 1, "move", []byte(`{"dx":1}`)); err == nil {
		t.Fatal("accepted stale action")
	}
	if i.players["u"].Sequence != 0 || i.players["u"].X != 0 || i.revision != 1 {
		t.Fatal("failed write mutated live state")
	}
	m.StopAll(ctx)
	recovered := NewTimedManager(time.Minute, func(context.Context, string) error { return nil })
	defer recovered.StopAll(ctx)
	if err := recovered.Recover(ctx, db); err != nil {
		t.Fatal(err)
	}
	if recovered.GetInstanceCount() != 0 || cache.Exists("game_match:i") {
		t.Fatal("stale match resumed")
	}
}

func TestDowntimeCountsTowardDeadline(t *testing.T) {
	ctx := context.Background()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"expired"}`)
	cache.Set("game_match:expired", `{"Version":1,"ID":"expired","RoomID":"r","DeadlineMS":1234,"Revision":4}`)
	delivered := make(chan Completion, 1)
	var m *Manager
	m = NewTimedManager(time.Hour, func(ctx context.Context, id string) error {
		_, _, err := m.CompleteInstance(ctx, id, recordCompletion{delivered})
		return err
	})
	if err := m.Recover(ctx, db); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-delivered:
		if c.CompletionID != "game-completion:expired" {
			t.Fatal(c)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expired match started another round")
	}
	m.loops.Wait()
	if cache.Exists("game_match:expired") {
		t.Fatal("expired checkpoint not released")
	}
}

func TestCompensatingStopDeletesCheckpoint(t *testing.T) {
	ctx := context.Background()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"match"}`)
	m := NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	if err := m.Recover(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateInstanceForRoom("match", "r"); err != nil {
		t.Fatal(err)
	}
	if !cache.Exists("game_match:match") {
		t.Fatal("missing initial checkpoint")
	}
	if err := m.RemoveInstance("match"); err != nil {
		t.Fatal(err)
	}
	m.loops.Wait()
	if cache.Exists("game_match:match") {
		t.Fatal("rolled back match can resurrect")
	}
}

func TestTaskCheckpointRecovery(t *testing.T) {
	ctx := context.Background()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	load := func() *Manager {
		m := NewTimedManager(4*time.Hour, func(context.Context, string) error { return nil })
		if err := m.Recover(ctx, db); err != nil {
			t.Fatal(err)
		}
		return m
	}
	// This V1 record predates Tasks and Results.
	old := checkpoint{Version: 1, ID: "i", RoomID: "r", DeadlineMS: time.Now().Add(4 * time.Hour).UnixMilli()}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	cache.Set("game_match:i", string(raw))
	m := load()
	i, err := m.GetInstance("i")
	if err != nil {
		t.Fatal(err)
	}
	task := scheduler.Task{ID: "tick", Type: "test", OwnerType: scheduler.Global, Interval: time.Hour, Recurring: true}
	if err = i.RegisterTask(task); err != nil {
		t.Fatal(err)
	}
	if err = i.Pause("tick"); err != nil {
		t.Fatal(err)
	}
	if err = i.UpdateInterval("tick", 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	p, err := i.GetProgress("tick")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.StopAll(ctx); err != nil {
		t.Fatal(err)
	}
	// Model downtime by adding two overdue tasks to the saved queue.
	raw, err = db.Get(ctx, "game_match:i").Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var cp checkpoint
	if err = json.Unmarshal(raw, &cp); err != nil {
		t.Fatal(err)
	}
	queue, err := scheduler.Restore(cp.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-90 * time.Minute)
	task.ID = "repeat"
	if err = queue.Register(task, start); err != nil {
		t.Fatal(err)
	}
	task.ID = "once"
	task.Recurring = false
	if err = queue.Register(task, start); err != nil {
		t.Fatal(err)
	}
	cp.Tasks = queue.Snapshot()
	raw, err = json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	cache.Set("game_match:i", string(raw))
	for n := 0; n < 2; n++ {
		m = load()
		i, err = m.GetInstance("i")
		if err != nil {
			t.Fatal(err)
		}
		limit := time.Now().Add(2 * time.Second)
		for {
			if _, ok := i.TaskResult("once"); ok {
				break
			}
			if time.Now().After(limit) {
				t.Fatal("missed overdue task")
			}
			time.Sleep(time.Millisecond)
		}
		if tick, ok := i.GetTask("tick"); !ok || tick.Interval != 30*time.Minute || tick.BaseInterval != time.Hour {
			t.Fatal(tick)
		}
		if q, err := i.GetProgress("tick"); err != nil || p != q {
			t.Fatal(q, p, err)
		}
		if r, _ := i.TaskResult("repeat"); r.Count != 1 || !r.LastDue.Equal(start.Add(time.Hour)) {
			t.Fatal(r)
		}
		if r, _ := i.TaskResult("once"); r.Count != 1 {
			t.Fatal(r)
		}
		if next, _ := i.GetTask("repeat"); !next.Due.Equal(start.Add(2 * time.Hour)) {
			t.Fatal(next)
		}
		if err = i.RegisterTask(task); err != scheduler.ErrDuplicate {
			t.Fatal("result ID reused", err)
		}
		if n == 1 {
			cache.Set("game_match:i", "replacement")
			if err = i.CancelTask("repeat"); err != errSuperseded {
				t.Fatal(err)
			}
			if _, ok := i.GetTask("repeat"); !ok {
				t.Fatal("failed cancellation leaked")
			}
		}
		if err = m.StopAll(ctx); err != nil {
			t.Fatal(err)
		}
	}
}
