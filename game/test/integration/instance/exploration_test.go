package instance

import (
	"context"
	"encoding/json"
	"fmt"
	"game/internal/character"
	"game/internal/config"
	"game/internal/exploration"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/tile"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func scoutOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func scoutClock(t *testing.T, fn func(*testing.T, *GameInstance)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		m.Configure(config.Rules{InitialFood: 150, Amount: 1, Interval: time.Second})
		i, err := m.CreateInstanceForRoom("i", "r")
		scoutOK(t, err)
		for _, u := range []string{"a", "b", "c", "d"} {
			_, err = i.Join("g", "r", u)
			staffFixture(t, i, u)
			scoutOK(t, err)
		}
		synctest.Wait()
		fn(t, i)
	})
}
func waitScout(d time.Duration) { time.Sleep(d); synctest.Wait() }
func assertCells(t *testing.T, i *GameInstance, u string, n int) {
	t.Helper()
	v, ok := i.MapView(u)
	if !ok || len(v.Tiles) != n {
		t.Fatal(u, len(v.Tiles), n)
	}
}
func manualTarget(i *GameInstance, user string, p tile.Position) []byte {
	base, _ := i.BasePosition(user)
	return []byte(fmt.Sprintf(`{"mode":"manual","x":%d,"y":%d}`, p.X-base.X, p.Y-base.Y))
}

func TestPhase4CPlayerClocks(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		initial, _ := i.ExplorationView("a")
		if initial.Population != 1 || initial.IntervalMS != 10000 || initial.Target == nil || initial.Mode != exploration.Random {
			t.Fatal(initial)
		}
		waitScout(4 * time.Second)
		frontier := i.ExplorationFrontier("a")
		for n, p := range frontier[:2] {
			_, err := i.Explore("g", "a", uint64(n+1), manualTarget(i, "a", p))
			scoutOK(t, err)
		}
		if _, err := i.Explore("g", "a", 3, []byte(`{"mode":"manual","x":0,"y":0}`)); err == nil {
			t.Fatal("scouted base accepted")
		}
		if _, err := i.Explore("g", "a", 2, []byte(`{"mode":"random"}`)); err == nil {
			t.Fatal("replay accepted")
		}
		if _, err := i.Explore("other", "a", 3, []byte(`{"mode":"random"}`)); err == nil {
			t.Fatal("wrong gateway accepted")
		}
		_, err := i.Recruit("g", "a", 3, []byte(`{"profession":"exploration","cost":2,"quantity":2}`))
		scoutOK(t, err)
		v, _ := i.ExplorationView("a")
		if v.Population != 3 || v.Mode != exploration.Manual || v.IntervalMS != 5000 || v.RemainingMS != 3000 {
			t.Fatal(v)
		}
		waitScout(3*time.Second - time.Nanosecond)
		assertCells(t, i, "a", 2)
		waitScout(time.Nanosecond)
		if !i.CanUseTile("a", frontier[1]) || i.CanUseTile("a", frontier[0]) {
			t.Fatal("wrong target")
		}
		v, _ = i.ExplorationView("a")
		if v.Mode != exploration.Random || v.RemainingMS != 5000 {
			t.Fatal(v)
		}
		waitScout(3 * time.Second)
		for _, u := range []string{"a", "b", "c", "d"} {
			assertCells(t, i, u, 3)
		}
		_, err = i.Reconnect("other", "a")
		scoutOK(t, err)
		v, _ = i.ExplorationView("a")
		if v.RemainingMS != 2000 {
			t.Fatal("reconnect reset", v)
		}
		waitScout(2 * time.Second)
		assertCells(t, i, "a", 4)
		scoutOK(t, i.TransitionPlayer("a", player.Eliminated))
		waitScout(20 * time.Second)
		assertCells(t, i, "a", 4)
		if _, ok := i.GetTask(explorationPrefix + "a"); ok {
			t.Fatal("task survived elimination")
		}
	})
}

func TestPhase4CFreezeAndModifiers(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		waitScout(4 * time.Second)
		state, _ := i.Gameplay("a")
		for _, c := range state.Roster() {
			if c.Template.Profession == character.Exploration {
				scoutOK(t, i.SetCharacterModifier("a", c.ID, 5000))
				if d, _ := i.GetExplorationInterval("a"); d != 10*time.Second {
					t.Fatal("power changed duration")
				}
				scoutOK(t, i.RemoveCharacter("a", c.ID))
			}
		}
		waitScout(12 * time.Second)
		p, err := i.GetExplorationProgress("a")
		if err != nil || p != 0.4 {
			t.Fatal(p, err)
		}
		assertCells(t, i, "a", 2)
		scoutOK(t, i.AddExplorationModifier("a", "test-slow", 50))
		_, err = i.AddCharacter("a", character.Exploration, 5)
		scoutOK(t, err)
		v, _ := i.ExplorationView("a")
		if v.Paused || v.IntervalMS != 20000 || v.RemainingMS != 12000 {
			t.Fatal(v)
		}
		waitScout(2 * time.Second)
		scoutOK(t, i.RemoveExplorationModifier("a", "test-slow"))
		waitScout(5 * time.Second)
		assertCells(t, i, "a", 3)
	})
}

func TestPhase4CExhaustionAndFog(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		// Complete the board, then allow one known path to reopen.
		scoutOK(t, i.SetRiverCrossing("a", "tech", true))
		scoutOK(t, i.AddExplorationModifier("a", "test", 100000))
		waitScout(5 * time.Second)
		assertCells(t, i, "a", 441)
		v, _ := i.ExplorationView("a")
		if !v.Paused || v.Target != nil {
			t.Fatal(v)
		}
		waitScout(10 * time.Second)
		base, _ := i.BasePosition("a")
		p := i.board.Neighbors(base)[0]
		scoutOK(t, i.ConcealRegion("a", []tile.Position{p}))
		waitScout(10*time.Millisecond - time.Nanosecond)
		assertCells(t, i, "a", 440)
		waitScout(time.Nanosecond)
		assertCells(t, i, "a", 441)
	})
}

func TestPhase4CDueBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// No background loop: the incoming command owns all overdue events.
		i, err := NewGameInstanceForRoom("i", "r")
		scoutOK(t, err)
		scoutOK(t, i.Start())
		defer i.Stop()
		_, err = i.Join("g", "r", "a")
		staffFixture(t, i, "a")
		scoutOK(t, err)
		target := *i.private.Exploration["a"].Target
		time.Sleep(10 * time.Second)
		_, err = i.Explore("g", "a", 1, []byte(`{"mode":"directional","x":10000,"y":0}`))
		scoutOK(t, err)
		if i.knowledge["a"].Fog.Knowledge(target) != fog.Scouted {
			t.Fatal("overdue choice redirected")
		}
		time.Sleep(20 * time.Second)
		_, err = i.Reconnect("new", "a")
		scoutOK(t, err)
		assertCells(t, i, "a", 5)
		if i.private.Exploration["a"].Mode != exploration.Directional {
			t.Fatal("lost destination")
		}
		if i.CancelTask(explorationPrefix+"a") != scheduler.ErrInvalid {
			t.Fatal("cancelled reserved task")
		}
	})
}

func TestPhase4CRecovery(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	load := func() *Manager {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		scoutOK(t, m.Recover(t.Context(), db))
		return m
	}
	m := load()
	defer m.StopAll(context.Background())
	i, err := m.CreateInstanceForRoom("i", "r")
	scoutOK(t, err)
	_, err = i.Join("g", "r", "a")
	staffFixture(t, i, "a")
	scoutOK(t, err)
	_, err = i.Explore("g", "a", 1, []byte(`{"mode":"directional","x":777,"y":-11}`))
	scoutOK(t, err)
	scoutOK(t, i.AddExplorationModifier("a", "debuff", 50))
	task, _ := i.GetTask(explorationPrefix + "a")
	snapshot := func(g *GameInstance) (exploration.State, uint64) {
		g.mu.RLock()
		defer g.mu.RUnlock()
		return g.private.Exploration["a"].Clone(), g.players["a"].Sequence
	}
	before, _ := snapshot(i)
	cache.Set("game_match:i", "conflict")
	if _, err = i.Explore("g", "a", 2, []byte(`{"mode":"random"}`)); err != errSuperseded {
		t.Fatal(err)
	}
	if after, seq := snapshot(i); !reflect.DeepEqual(before, after) || seq != 1 {
		t.Fatal("failed action persisted")
	}
	cache.Set("game_match:i", i.saved)
	scoutOK(t, m.StopAll(context.Background()))
	n := load()
	defer n.StopAll(context.Background())
	j, err := n.GetInstance("i")
	scoutOK(t, err)
	restored, _ := j.GetTask(task.ID)
	if after, _ := snapshot(j); !restored.Due.Equal(task.Due) || !reflect.DeepEqual(before, after) {
		t.Fatal("lost phase or RNG")
	}
	// Simulate a delayed event and a failed checkpoint while consuming it.
	scoutOK(t, n.StopAll(context.Background()))
	var cp checkpoint
	scoutOK(t, json.Unmarshal([]byte(j.saved), &cp))
	for k := range cp.Tasks {
		if cp.Tasks[k].ID == task.ID {
			cp.Tasks[k].Due = time.Now().Add(-time.Second)
		}
	}
	j.tasks, err = scheduler.Restore(cp.Tasks)
	scoutOK(t, err)
	j.state = StateRunning
	cache.Set("game_match:i", "conflict")
	if _, _, err = j.step(false); err != errSuperseded {
		t.Fatal(err)
	}
	assertCells(t, j, "a", 2)
	if !reflect.DeepEqual(before, j.private.Exploration["a"]) {
		t.Fatal("failed tick consumed RNG")
	}
	cache.Set("game_match:i", j.saved)
	_, _, err = j.step(false)
	scoutOK(t, err)
	assertCells(t, j, "a", 3)
}

func TestPhase4CManyMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		matches := make([]*GameInstance, 32)
		for n := range matches {
			id := fmt.Sprint(n)
			i, err := m.CreateInstanceForRoom(id, "r"+id)
			scoutOK(t, err)
			matches[n] = i
			for _, u := range []string{"a", "b", "c", "d"} {
				_, err := i.Join("g", "r"+id, u)
				staffFixture(t, i, u)
				scoutOK(t, err)
				if view, ok := i.ExplorationView(u); !ok || view.Mode != exploration.Random {
					t.Fatal("not automatic")
				}
			}
		}
		waitScout(time.Minute)
		for _, i := range matches {
			for _, u := range []string{"a", "b", "c", "d"} {
				assertCells(t, i, u, 8)
				if len(i.GetTasksByOwner(scheduler.Player, u)) != 4 {
					t.Fatal("duplicate clock")
				}
			}
		}
	})
}

func TestPhase4CPopulationTable(t *testing.T) {
	s := exploration.New(1)
	for p := 1; p <= 15; p++ {
		want := (20 * time.Second) / time.Duration(p+1)
		if got := s.Duration(p); got != want {
			t.Fatal(p, got, want)
		}
	}
}
