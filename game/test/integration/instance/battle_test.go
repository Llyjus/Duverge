package instance

import (
	"context"
	"game/internal/character"
	"game/internal/scheduler"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"testing/synctest"
	"time"
)

func TestPhase6ACheckpoint(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	i.db = db
	id, e := i.StartBattle("contest", "a", "b", time.Minute)
	scoutOK(t, e)
	for _, u := range []string{"a", "b"} {
		_, e = i.BattleAction("g", u, 1, "deployBattle", []byte(`{"battle_id":"1","character_ids":["1"]}`))
		scoutOK(t, e)
	}
	confirm := func(x *GameInstance, u string) error {
		_, e := x.BattleAction("g", u, 2, "confirmBattle", []byte(`{"battle_id":"1"}`))
		return e
	}
	scoutOK(t, confirm(i, "a"))
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if confirm(i, "b") == nil {
		t.Fatal("write conflict ignored")
	}
	for _, u := range []string{"a", "b"} {
		p, _ := i.Gameplay(u)
		if p.Attributes().Population.Military != 1 || !i.battleLocked(u+":1") {
			t.Fatal("lost participant", u)
		}
	}
	if _, ok := i.BattleResult(id); ok || i.players["b"].Sequence != 1 {
		t.Fatal("partial result")
	}
	if _, _, e := i.stepLocked(false, i.private.Battles.Active[id].Due); e != errSuperseded {
		t.Fatal(e)
	}
	if _, ok := i.BattleResult(id); ok || !i.battleLocked("b:1") {
		t.Fatal("timeout rollback")
	}
	cache.Set("game_match:i", saved)
	restore := func() (*Manager, *GameInstance) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		scoutOK(t, m.Recover(t.Context(), db))
		j, e := m.GetInstance("i")
		scoutOK(t, e)
		return m, j
	}
	m, j := restore()
	defer m.StopAll(context.Background())
	if len(j.GetTasksByOwner(scheduler.Battle, id)) != 1 || j.RemoveCharacter("a", "a:1") == nil || confirm(j, "a") == nil {
		t.Fatal("lost locks or sequence")
	}
	scoutOK(t, confirm(j, "b"))
	scoutOK(t, m.StopAll(context.Background()))
	m2, k := restore()
	defer m2.StopAll(context.Background())
	r, ok := k.BattleResult(id)
	if !ok || r.Losses != [2]int{1, 1} || r.Winner != "" || len(k.GetTasksByOwner(scheduler.Battle, id)) != 0 || confirm(k, "b") == nil {
		t.Fatal(r)
	}
	for _, u := range []string{"a", "b"} {
		p, _ := k.Gameplay(u)
		if p.Attributes().Population.Military != 0 {
			t.Fatal(u)
		}
	}
}

func TestPhase6ARejectInvalidLocks(t *testing.T) {
	i := eventMatch(t, "a", "b", "c")
	defer i.Stop()
	a, e := i.StartBattle("contest", "a", "b", 0)
	scoutOK(t, e)
	b, e := i.StartBattle("contest", "a", "c", 0)
	scoutOK(t, e)
	for _, id := range []string{a, b} {
		m := i.private.Battles.Active[id]
		m.Sides[0].IDs = []string{"a:1"}
		i.private.Battles.Active[id] = m
	}
	if i.restoreBattles(map[string]bool{}) == nil {
		t.Fatal("duplicate lock")
	}
	m := i.private.Battles.Active[b]
	m.Sides[0].IDs = []string{"a:2"}
	i.private.Battles.Active[b] = m
	if i.restoreBattles(map[string]bool{}) == nil {
		t.Fatal("civilian")
	}
	_, e = i.AddCharacter("a", character.Military, 2)
	scoutOK(t, e)
	m.Sides[0].IDs = []string{"a:4"}
	i.private.Battles.Active[b] = m
	scoutOK(t, i.restoreBattles(map[string]bool{}))
	scoutOK(t, i.tasks.Cancel(battlePrefix+b))
	if i.restoreBattles(map[string]bool{}) == nil {
		t.Fatal("missing deadline")
	}
}

func TestBattleWindowOverride(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c")
		defer i.Stop()
		for _, tc := range []struct {
			target       string
			window, want time.Duration
		}{{"b", 0, 15 * time.Second}, {"c", 3 * time.Second, 3 * time.Second}} {
			id, err := i.StartBattle("contest", "a", tc.target, tc.window)
			scoutOK(t, err)
			want := time.Now().Add(tc.want)
			task, ok := i.GetTask(battlePrefix + id)
			if !ok || !task.Due.Equal(want) || !i.private.Battles.Active[id].Due.Equal(want) {
				t.Fatalf("battle %s expected deadline %v, got %v", id, want, task.Due)
			}
		}
	})
}
