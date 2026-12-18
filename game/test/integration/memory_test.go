package instance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"game/internal/character"
	"game/internal/instance"
	"game/internal/scheduler"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestMemoryHotPath(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	if err := m.RecoverMemory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var server string
	for n := 0; n < 3; n++ {
		id := fmt.Sprint(n)
		cache.Set("room:"+id, fmt.Sprintf(`{"status":"in_game","gameInstanceId":"%s"}`, id))
		i, err := m.CreateInstanceForRoom(id, id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := cache.Get("game_match:" + id)
		var meta map[string]any
		if json.Unmarshal([]byte(raw), &meta) != nil || len(meta) != 7 || meta["Version"] != float64(2) || meta["State"] != "running" || meta["ID"] != id || meta["RoomID"] != id || meta["DeadlineMS"] == nil || meta["CreatedAt"] == nil {
			t.Fatal(raw)
		}
		if n == 0 {
			server, _ = meta["ServerID"].(string)
		}
		if server == "" || meta["ServerID"] != server || !cache.Exists("game_server:"+server) {
			t.Fatal("missing shared lease", raw)
		}
		before := cache.CommandCount()
		if _, err = i.Join("g", id, "secret"); err != nil {
			t.Fatal(err)
		}
		for seq := uint64(1); seq <= 100; seq++ {
			if _, err = i.Move("g", "secret", seq, "move", []byte(`{"dx":1}`)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = i.AddCharacter("secret", character.Production, 2); err != nil {
			t.Fatal(err)
		}
		if err = i.RegisterTask(scheduler.Task{ID: "tick", Type: "test", OwnerType: scheduler.Global, Interval: time.Millisecond}); err != nil {
			t.Fatal(err)
		}
		limit := time.Now().Add(time.Second)
		for {
			if r, ok := i.TaskResult("tick"); ok && r.Count == 1 {
				break
			}
			if time.Now().After(limit) {
				t.Fatal("task never fired")
			}
			time.Sleep(time.Millisecond)
		}
		if _, err = i.Reconnect("new", "secret"); err != nil {
			t.Fatal(err)
		}
		if _, err = i.Move("new", "secret", 101, "move", []byte(`{"dx":1}`)); err != nil {
			t.Fatal(err)
		}
		if delta := cache.CommandCount() - before; delta != 0 {
			t.Fatalf("%d Redis commands during gameplay", delta)
		}
		if got, _ := cache.Get("game_match:" + id); got != raw {
			t.Fatal("metadata changed", got)
		}
	}
}

func BenchmarkMemoryMatches(b *testing.B) {
	m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	var index atomic.Uint64
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		id := fmt.Sprint(index.Add(1))
		i, err := m.CreateInstanceForRoom(id, id)
		if err != nil {
			b.Error(err)
			return
		}
		if _, err = i.Join("g", id, "a"); err != nil {
			b.Error(err)
			return
		}
		for seq := uint64(1); pb.Next(); seq++ {
			if _, err = i.Move("g", "a", seq, "move", []byte(`{"dx":1}`)); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func TestMemoryConcurrentMatches(t *testing.T) {
	const count = 32
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	if err := m.RecoverMemory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var players sync.WaitGroup
	matches := make([]*instance.GameInstance, count)
	for n := range matches {
		id := fmt.Sprint(n)
		cache.Set("room:"+id, fmt.Sprintf(`{"status":"in_game","gameInstanceId":"%s"}`, id))
		i, err := m.CreateInstanceForRoom(id, id)
		if err != nil {
			t.Fatal(err)
		}
		matches[n] = i
		if err = i.RegisterTask(scheduler.Task{ID: "tick", Type: "test", OwnerType: scheduler.Global, Interval: time.Millisecond, Recurring: true}); err != nil {
			t.Fatal(err)
		}
		for u := range 4 {
			players.Go(func() {
				user := fmt.Sprint(u)
				if _, err := i.Join("g", id, user); err != nil {
					t.Error(err)
					return
				}
				for seq := uint64(1); seq <= 100; seq++ {
					if _, err := i.Move("g", user, seq, "move", []byte(`{"dx":1}`)); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
	}
	players.Wait()
	rec := &roomCompletionRecorder{}
	for _, i := range matches {
		update, err := i.Reconnect("g", "0")
		if err != nil || update.Revision != 404 || len(update.Targets["g"]) != 4 {
			t.Fatal("cross-match revision or routes", update, err)
		}
		if _, ok, err := m.CompleteInstance(t.Context(), i.GetID(), rec); err != nil || !ok {
			t.Fatal(err)
		}
		if i.Context().Err() == nil || cache.Exists("game_match:"+i.GetID()) {
			t.Fatal("match still active")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := m.StopAll(ctx); err != nil || m.GetInstanceCount() != 0 || len(rec.events) != count {
		t.Fatal("leaked loop or completion", err)
	}
}
