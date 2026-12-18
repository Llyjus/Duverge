package instance

import (
	"context"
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
