package instance_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"game/internal/character"
	"game/internal/instance"
	"game/internal/loadout"
	"game/internal/player"
	"game/internal/scheduler"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func seedRoles(t *testing.T, i *instance.GameInstance, user string) {
	t.Helper()
	for _, role := range character.Professions() {
		if _, err := i.AddCharacter(user, role, 1); err != nil {
			t.Fatal(user, role, err)
		}
	}
}

// gameplayMatch supplies a working roster for scenarios that exercise existing units.
func gameplayMatch(t *testing.T, users ...string) *instance.GameInstance {
	t.Helper()
	i := emptyMatch(t, users...)
	for _, user := range users {
		seedRoles(t, i, user)
	}
	return i
}

func emptyMatch(t *testing.T, users ...string) *instance.GameInstance {
	t.Helper()
	m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	t.Cleanup(func() { m.StopAll(context.Background()) })
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range users {
		if _, err := i.Join("g", "r", user); err != nil {
			t.Fatal(err)
		}
	}
	return i
}

func gameplayState(t *testing.T, i *instance.GameInstance, user string) player.State {
	t.Helper()
	s, ok := i.Gameplay(user)
	if !ok {
		t.Fatal("missing", user)
	}
	return s
}

func customPreset(t *testing.T) loadout.Locked {
	t.Helper()
	templates := character.DefaultTemplates()
	templates[0].ID = "secret-hero"
	templates[1].ID = "secret-unit"
	templates[1].Base = 1234
	templates[1].PassiveIDs = []string{"alpha", "beta"}
	l, err := loadout.FromTemplates(templates)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestPhase2Gameplay(t *testing.T) {
	t.Run("four users twelve IDs", func(t *testing.T) {
		users := []string{"a", "b", "c", "d"}
		i := emptyMatch(t, users...)
		ids := map[string]bool{}
		for _, u := range users {
			if s := gameplayState(t, i, u); len(s.Roster()) != 0 || s.Attributes().Population.Total() != 0 {
				t.Fatal(s)
			}
			seedRoles(t, i, u)
			s := gameplayState(t, i, u)
			if s.Attributes().Population.Total() != 3 || s.BaseHP() != 10 {
				t.Fatal(s)
			}
			for _, c := range s.Roster() {
				if ids[c.ID] || c.OwnerID != u {
					t.Fatal(c)
				}
				ids[c.ID] = true
			}
		}
		if len(ids) != 12 {
			t.Fatal(ids)
		}
	})
	t.Run("fifth rejected existing readmitted", func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c", "d")
		if _, err := i.Join("g", "r", "e"); !errors.Is(err, instance.ErrFull) {
			t.Fatal(err)
		}
		if _, ok := i.Gameplay("e"); ok {
			t.Fatal("unexpected state")
		}
		if u, err := i.Join("new", "r", "d"); err != nil || u.Revision != 4 {
			t.Fatal(err, u)
		}
	})
	t.Run("failed preset reserves no seat", func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c")
		if _, err := i.JoinWithLoadout("g", "r", "d", loadout.Locked{}); err == nil {
			t.Fatal("invalid preset")
		}
		if _, ok := i.Gameplay("d"); ok {
			t.Fatal("leak")
		}
		if u, err := i.Join("g", "r", "e"); err != nil || u.Revision != 4 {
			t.Fatal(u, err)
		}
	})
	t.Run("custom preset determines added units", func(t *testing.T) {
		i := gameplayMatch(t)
		if _, err := i.JoinWithLoadout("g", "r", "a", customPreset(t)); err != nil {
			t.Fatal(err)
		}
		seedRoles(t, i, "a")
		s := gameplayState(t, i, "a")
		if s.Attributes().Power.Military.Base != 1234 || s.Roster()[0].Template.ID != "secret-unit" || len(s.GlobalPassives()) != 2 {
			t.Fatal(s)
		}
	})
	t.Run("repeat join preserves roster and preset", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		if _, err := i.AddCharacter("a", character.Military, 2); err != nil {
			t.Fatal(err)
		}
		before := gameplayState(t, i, "a")
		u, err := i.JoinWithLoadout("new", "r", "a", customPreset(t))
		if err != nil || u.Revision != 1 || !reflect.DeepEqual(before, gameplayState(t, i, "a")) {
			t.Fatal(err, u)
		}
	})
	t.Run("reconnect retains sequence and gameplay", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		if _, err := i.Move("g", "a", 1, "move", []byte(`{"dy":1}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := i.AddCharacter("a", character.Exploration, 2); err != nil {
			t.Fatal(err)
		}
		before := gameplayState(t, i, "a")
		if _, err := i.Reconnect("new", "a"); err != nil {
			t.Fatal(err)
		}
		if _, err := i.Move("g", "a", 2, "move", []byte(`{"dx":1}`)); err == nil {
			t.Fatal("old route")
		}
		if _, err := i.Move("new", "a", 2, "move", []byte(`{"dx":1}`)); err != nil || !reflect.DeepEqual(before, gameplayState(t, i, "a")) {
			t.Fatal(err)
		}
	})
	t.Run("missing user cannot resume", func(t *testing.T) {
		i := gameplayMatch(t)
		if _, err := i.Reconnect("g", "a"); err == nil {
			t.Fatal("unexpected reconnect")
		}
		if _, ok := i.Gameplay("a"); ok {
			t.Fatal("created player")
		}
	})
	t.Run("one player cannot edit another", func(t *testing.T) {
		i := gameplayMatch(t, "a", "b")
		before := gameplayState(t, i, "a")
		id := before.Roster()[0].ID
		if i.RemoveCharacter("b", id) == nil || i.SetCharacterModifier("b", id, 200) == nil || i.SetCharacterStatus("b", id, character.Working) == nil {
			t.Fatal("foreign ID")
		}
		if _, err := i.AddCharacter("b", character.Military, 3); err != nil || !reflect.DeepEqual(before, gameplayState(t, i, "a")) {
			t.Fatal(err)
		}
	})
	t.Run("private view edits detached", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		s := gameplayState(t, i, "a")
		if err := s.Remove(s.Roster()[0].ID); err != nil {
			t.Fatal(err)
		}
		if gameplayState(t, i, "a").Attributes().Population.Total() != 3 {
			t.Fatal("escaped reference")
		}
	})
	t.Run("broadcast only includes movement fields", func(t *testing.T) {
		i := gameplayMatch(t, "b")
		check := func(u instance.Update, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				Revision uint64                     `json:"revision"`
				End      int64                      `json:"ends_at_unix_ms"`
				Players  map[string]instance.Player `json:"players"`
			}
			if err := json.Unmarshal(u.State, &wire); err != nil {
				t.Fatal(err)
			}
			expected, err := json.Marshal(wire)
			if err != nil || len(wire.Players) != 2 || string(expected) != string(u.State) {
				t.Fatalf("unexpected fields %s", u.State)
			}
		}
		check(i.JoinWithLoadout("g", "r", "a", customPreset(t)))
		check(i.Move("g", "a", 1, "move", []byte(`{"dx":1}`)))
		check(i.Reconnect("new", "b"))
	})
	t.Run("concurrent same player joins", func(t *testing.T) {
		i := gameplayMatch(t)
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				u, err := i.Join("g", "r", "a")
				if err != nil || u.Revision != 1 {
					t.Error(err, u)
				}
			})
		}
		wg.Wait()
		if len(gameplayState(t, i, "a").Roster()) != 0 {
			t.Fatal("repeat join created units")
		}
	})
	t.Run("concurrent seats", func(t *testing.T) {
		i := gameplayMatch(t)
		var wg sync.WaitGroup
		for j := range 20 {
			wg.Go(func() {
				if _, err := i.Join("g", "r", fmt.Sprint(j)); err != nil && !errors.Is(err, instance.ErrFull) {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		count := 0
		for j := range 20 {
			if _, ok := i.Gameplay(fmt.Sprint(j)); ok {
				count++
			}
		}
		if count != 4 {
			t.Fatal(count)
		}
	})
	t.Run("concurrent edits and reads", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		var wg sync.WaitGroup
		for range 32 {
			wg.Go(func() {
				if _, err := i.AddCharacter("a", character.Production, 2); err != nil {
					t.Error(err)
				}
				s, _ := i.Gameplay("a")
				if len(s.Roster()) != s.Attributes().Population.Total() {
					t.Error("torn read")
				}
			})
		}
		wg.Wait()
		s := gameplayState(t, i, "a")
		if s.Attributes().Power.Production.Base != 58600 || len(s.Roster()) != 35 {
			t.Fatal(s.Attributes())
		}
	})
	t.Run("task ownership survives edits", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		id := gameplayState(t, i, "a").Roster()[0].ID
		if err := i.RegisterTask(scheduler.Task{ID: "verify", OwnerType: scheduler.Character, OwnerID: id, Type: "work", Interval: time.Minute}); err != nil {
			t.Fatal(err)
		}
		if err := i.SetCharacterStatus("a", id, character.Working); err != nil {
			t.Fatal(err)
		}
		if len(i.GetTasksByOwner(scheduler.Character, id)) != 1 {
			t.Fatal("task lost")
		}
	})
	t.Run("inactive player cannot mutate", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		if err := i.TransitionPlayer("a", player.Eliminated); err != nil {
			t.Fatal(err)
		}
		if _, err := i.AddCharacter("a", character.Military, 2); err == nil {
			t.Fatal("added")
		}
		if _, err := i.Join("g", "r", "a"); err != nil || gameplayState(t, i, "a").Status() != player.Eliminated {
			t.Fatal(err)
		}
	})
	t.Run("closed match refuses gameplay", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		if err := i.Stop(); err != nil {
			t.Fatal(err)
		}
		if _, err := i.AddCharacter("a", character.Military, 1); !errors.Is(err, instance.ErrInvalidState) {
			t.Fatal(err)
		}
	})
}

func gameplayCache(t *testing.T) (*miniredis.Miniredis, func() *instance.Manager) {
	t.Helper()
	cache := miniredis.RunT(t)
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { db.Close() })
	return cache, func() *instance.Manager {
		m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
		t.Cleanup(func() { m.StopAll(context.Background()) })
		if err := m.Recover(context.Background(), db); err != nil {
			t.Fatal(err)
		}
		return m
	}
}

func TestPhase2Redis(t *testing.T) {
	t.Run("restore preset modifiers IDs and tasks", func(t *testing.T) {
		_, load := gameplayCache(t)
		m := load()
		i, err := m.CreateInstanceForRoom("i", "r")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := i.JoinWithLoadout("g", "r", "a", customPreset(t)); err != nil {
			t.Fatal(err)
		}
		seedRoles(t, i, "a")
		c, err := i.AddCharacter("a", character.Production, 2)
		if err != nil {
			t.Fatal(err)
		}
		if err := i.SetCharacterModifier("a", c.ID, -350); err != nil {
			t.Fatal(err)
		}
		if err := i.SetCharacterStatus("a", c.ID, character.Working); err != nil {
			t.Fatal(err)
		}
		if err := i.RegisterTask(scheduler.Task{ID: "task", Type: "work", OwnerType: scheduler.Character, OwnerID: c.ID, Interval: time.Minute}); err != nil {
			t.Fatal(err)
		}
		last, err := i.AddCharacter("a", character.Exploration, 3)
		if err != nil {
			t.Fatal(err)
		}
		if err := i.RemoveCharacter("a", last.ID); err != nil {
			t.Fatal(err)
		}
		before := gameplayState(t, i, "a")
		if err := m.StopAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		restored, err := load().GetInstance("i")
		if err != nil {
			t.Fatal(err)
		}
		after := gameplayState(t, restored, "a")
		if !reflect.DeepEqual(before, after) || after.Attributes().Power.Production.Effective != 2450 || len(restored.GetTasksByOwner(scheduler.Character, c.ID)) != 1 {
			t.Fatal(after)
		}
		next, err := restored.AddCharacter("a", character.Military, 1)
		if err != nil || next.ID == last.ID || next.Template.ID != "secret-unit" {
			t.Fatal(next, err)
		}
	})
	t.Run("legacy V1 uses default preset and retains routes", func(t *testing.T) {
		cache, load := gameplayCache(t)
		cache.Set("game_match:i", fmt.Sprintf(`{"Version":1,"ID":"i","RoomID":"r","DeadlineMS":%d,"Players":{" x ":{"sequence":2}},"Routes":{" x ":"g"}}`, time.Now().Add(time.Hour).UnixMilli()))
		i, err := load().GetInstance("i")
		if err != nil {
			t.Fatal(err)
		}
		if s := gameplayState(t, i, " x "); len(s.Roster()) != 0 || !reflect.DeepEqual(s.Loadout(), loadout.Default()) {
			t.Fatal("legacy recovery should use the default preset without inventing units")
		}
		u, err := i.Move("g", " x ", 3, "move", []byte(`{"dx":1}`))
		if err != nil || u.Revision != 1 {
			t.Fatal(err, u)
		}
		raw, _ := cache.Get("game_match:i")
		var cp struct {
			Version  int
			Gameplay map[string]player.Snapshot
		}
		if json.Unmarshal([]byte(raw), &cp) != nil || cp.Version != 1 || len(cp.Gameplay) != 1 {
			t.Fatal(raw)
		}
	})
	t.Run("incomplete gameplay left for inspection", func(t *testing.T) {
		cache, load := gameplayCache(t)
		raw := fmt.Sprintf(`{"Version":1,"ID":"i","RoomID":"r","DeadlineMS":%d,"Players":{"a":{}},"Gameplay":{}}`, time.Now().Add(time.Hour).UnixMilli())
		cache.Set("game_match:i", raw)
		if _, err := load().GetInstance("i"); !errors.Is(err, instance.ErrInstanceNotFound) {
			t.Fatal(err)
		}
		if got, _ := cache.Get("game_match:i"); got != raw {
			t.Fatal("corrupt checkpoint overwritten")
		}
	})
	t.Run("join rollback and retry", func(t *testing.T) {
		cache, load := gameplayCache(t)
		i, err := load().CreateInstanceForRoom("i", "r")
		if err != nil {
			t.Fatal(err)
		}
		cache.Del("room:r")
		if _, err := i.Join("g", "r", "a"); err == nil {
			t.Fatal("write succeeded")
		}
		if _, ok := i.Gameplay("a"); ok {
			t.Fatal("leak")
		}
		cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
		if u, err := i.Join("g", "r", "a"); err != nil || u.Revision != 1 {
			t.Fatal(err, u)
		}
	})
	t.Run("roster changes roll back on lost ownership", func(t *testing.T) {
		cache, load := gameplayCache(t)
		i, err := load().CreateInstanceForRoom("i", "r")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := i.Join("g", "r", "a"); err != nil {
			t.Fatal(err)
		}
		seedRoles(t, i, "a")
		before := gameplayState(t, i, "a")
		id := before.Roster()[0].ID
		cache.Del("room:r")
		if _, err := i.AddCharacter("a", character.Military, 4); err == nil || i.RemoveCharacter("a", id) == nil || i.SetCharacterModifier("a", id, 10) == nil || i.TransitionPlayer("a", player.Eliminated) == nil {
			t.Fatal("unexpected commit")
		}
		if !reflect.DeepEqual(before, gameplayState(t, i, "a")) {
			t.Fatal("leaked state")
		}
	})
}
