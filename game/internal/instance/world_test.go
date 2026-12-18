package instance

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestUnlimitedMatchSleepsAndResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewTimedManager(0, func(context.Context, string) error { t.Error("automatic completion"); return nil })
		defer m.StopAll(context.Background())
		i, err := m.CreateInstanceForRoom("i", "r")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(365 * 24 * time.Hour)
		synctest.Wait()
		if i.GetState() != StateRunning || i.endsAtMillis() != 0 {
			t.Fatal("expired idle match")
		}
		// Use a fresh game so that first admission has no catch-up income.
		j, err := m.CreateInstanceForRoom("j", "s")
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		u, err := j.Join("g", "s", "a")
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if json.Unmarshal(u.State, &fields) != nil || fields["ends_at_unix_ms"] != nil {
			t.Fatal(string(u.State))
		}
		time.Sleep(90 * time.Second)
		synctest.Wait()
		w, ok := j.Wallet("a")
		if !ok || w.Recruitment.TotalEarned != 1 || w.FoodDebt != 120 {
			t.Fatal(w)
		}
	})
}

func TestWorldAdmissionAndUnlimitedRecovery(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	load := func() *Manager {
		m := NewTimedManager(0, func(context.Context, string) error { t.Error("early finish"); return nil })
		if err := m.Recover(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := load()
	defer m.StopAll(context.Background())
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := i.MapPreview("other"); err == nil {
		t.Fatal("wrong room")
	}
	preview, err := i.MapPreview("r")
	var fields map[string]string
	if err != nil || json.Unmarshal(preview, &fields) != nil || len(fields) != 2 || fields["map_theme"] == "" || fields["map_theme_zh"] == "" || len(i.players) != 0 {
		t.Fatal(string(preview), err)
	}
	for _, user := range []string{"z", "a", "b", "d"} {
		if _, err = i.Join("g", "r", user); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = i.Join("g", "r", "overflow"); err != ErrFull {
		t.Fatal(err)
	}
	m.StopAll(context.Background())
	n := load()
	defer n.StopAll(context.Background())
	j, err := n.GetInstance("i")
	if err != nil {
		t.Fatal(err)
	}
	if j.endsAtMillis() != 0 || !reflect.DeepEqual(i.board, j.board) {
		t.Fatal("changed map or deadline")
	}
	for _, user := range []string{"z", "a", "b", "d"} {
		a, ok := i.BasePosition(user)
		b, restored := j.BasePosition(user)
		if !ok || !restored || a != b {
			t.Fatal(user, a, b)
		}
	}
	if _, err = j.Reconnect("g", "z"); err != nil {
		t.Fatal(err)
	}
}

func TestUnlimitedMemoryMetadata(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	m := NewTimedManager(0, func(context.Context, string) error { t.Error("unexpected completion"); return nil })
	defer m.StopAll(context.Background())
	if err := m.RecoverMemory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cache.Get("game_match:i")
	var record map[string]any
	if err != nil || cache.TTL("game_match:i") != 0 || json.Unmarshal([]byte(raw), &record) != nil || record["DeadlineMS"] != float64(0) || record["World"] != nil {
		t.Fatal(raw, err)
	}
	if _, err = i.Join("g", "r", "a"); err != nil {
		t.Fatal(err)
	}
	if after, _ := cache.Get("game_match:i"); after != raw {
		t.Fatal("rewrote memory record")
	}
	if err = m.RemoveInstance("i"); err != nil || cache.Exists("game_match:i") {
		t.Fatal("rollback left a record", err)
	}
}

func TestWorldAdmissionRollback(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	m := NewTimedManager(0, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	if err := m.Recover(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	cache.Set("room:r", `{"status":"waiting"}`)
	if _, err = i.Join("g", "r", "a"); err != errSuperseded {
		t.Fatal(err)
	}
	if _, ok := i.BasePosition("a"); ok {
		t.Fatal("failed admission consumed spawn")
	}
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	if _, err = i.Join("g", "r", "b"); err != nil {
		t.Fatal(err)
	}
	if p, ok := i.BasePosition("b"); !ok || p != i.board.Bases[0] {
		t.Fatal(p)
	}
}
