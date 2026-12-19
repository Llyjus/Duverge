package instance

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func memoryFixture(t *testing.T) (*Manager, *GameInstance, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { db.Close() })
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	m := NewTimedManager(time.Hour, func(ctx context.Context, id string) error { return nil })
	t.Cleanup(func() { m.StopAll(context.Background()) })
	if err := m.RecoverMemory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	return m, i, cache, db
}

func TestMemoryLeaseFencing(t *testing.T) {
	m, i, cache, db := memoryFixture(t)
	key := serverPrefix + m.lease.id
	cache.FastForward(10 * time.Second)
	if !m.lease.renew(t.Context(), db) || cache.TTL(key) != leaseTTL {
		t.Fatal("failed to refresh shared lease")
	}
	cache.SetError("ERR transient")
	if !m.lease.renew(t.Context(), db) {
		t.Fatal("abandoned unexpired lease on transient error")
	}
	cache.SetError("")
	if _, err := i.Join("g", "r", "a"); err != nil {
		t.Fatal(err)
	}
	cache.FastForward(leaseTTL)
	if m.lease.renew(t.Context(), db) || cache.Exists(key) {
		t.Fatal("resurrected expired lease")
	}
	if _, err := i.Move("g", "a", 1, "move", []byte(`{"dx":1}`)); err == nil {
		t.Fatal("accepted stale move")
	}
	if _, err := i.Reconnect("b", "a"); err == nil {
		t.Fatal("accepted stale reconnect")
	}
	if _, _, err := i.Complete(); !errors.Is(err, errSuperseded) {
		t.Fatal("stale completion", err)
	}
	if _, err := m.CreateInstanceForRoom("b", "r"); !errors.Is(err, ErrManagerClosed) {
		t.Fatal("accepted new match", err)
	}
}

func TestMemoryCrashAndOutbox(t *testing.T) {
	m, i, cache, db := memoryFixture(t)
	ctx := t.Context()
	other := NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	defer other.StopAll(ctx)
	if err := other.Recover(ctx, db); err != nil || other.GetInstanceCount() != 0 {
		t.Fatal("reconstructed memory match", err)
	}
	if _, err := other.CreateInstanceForRoom("i", "r"); !errors.Is(err, errSuperseded) {
		t.Fatal("overwrote live match", err)
	}
	if _, err := i.Join("g", "r", "secret"); err != nil {
		t.Fatal(err)
	}
	events := make(chan Completion, 2)
	cache.SetError("ERR unavailable")
	if _, _, err := m.CompleteInstance(ctx, "i", recordCompletion{events}); err == nil || len(events) != 0 {
		t.Fatal("notified before durable", err)
	}
	cache.SetError("")
	event, _, err := i.Complete()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := cache.Get("game_match:i")
	var meta memoryRecord
	if json.Unmarshal([]byte(raw), &meta) != nil || meta.Pending == nil || *meta.Pending != event || cache.TTL("game_match:i") != 0 {
		t.Fatal(raw)
	}
	sanitized, _ := json.Marshal(meta)
	if string(sanitized) != raw {
		t.Fatal("unexpected pending data", raw)
	}
	m.StopAll(ctx)
	cache.Del("room:r")
	var replay *Manager
	replay = NewTimedManager(time.Minute, func(ctx context.Context, id string) error {
		_, _, err := replay.CompleteInstance(ctx, id, recordCompletion{events})
		return err
	})
	defer replay.StopAll(ctx)
	if err := replay.RecoverMemory(ctx, db); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-events:
		if got != event {
			t.Fatal(got, event)
		}
	case <-time.After(time.Second):
		t.Fatal("no replay")
	}
	replay.loops.Wait()
	if cache.Exists("game_match:i") || replay.GetInstanceCount() != 0 {
		t.Fatal("pending not removed after ACK")
	}
}

func TestMemoryDrain(t *testing.T) {
	m, i, _, _ := memoryFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if err := m.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := m.CreateInstanceForRoom("next", "r"); !errors.Is(err, ErrManagerClosed) {
		t.Fatal(err)
	}
	if _, err := i.Join("g", "r", "u"); err != nil {
		t.Fatal(err)
	}
	if _, accepted, err := m.CompleteInstance(t.Context(), "i", recordCompletion{make(chan Completion, 1)}); err != nil || !accepted {
		t.Fatal(err)
	}
	if err := m.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
}
