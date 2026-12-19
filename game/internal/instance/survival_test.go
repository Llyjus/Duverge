package instance

import (
	"context"
	"encoding/json"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/survival"
	"game/internal/tile"
	"game/internal/visibility"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"testing/synctest"
	"time"
)

func findWater(t *testing.T, i *GameInstance) tile.Position {
	t.Helper()
	base, _ := i.BasePosition("a")
	for n := 0; n < 45; n++ {
		var near tile.Position
		best := 100
		for _, p := range i.ExplorationFrontier("a") {
			if d := base.Distance(p); d < best {
				best = d
				near = p
			}
		}
		if best > 4 {
			t.Fatal("no reachable fresh water")
		}
		scoutOK(t, i.ScoutTile("a", near))
		if s, _ := i.Survival("a"); s.Found {
			return s.Source
		}
	}
	t.Fatal("no source")
	return tile.Position{}
}

var bindWater = []byte(`{"character_id":"2"}`)

func TestPhase4DWater(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		ps := i.ExplorationFrontier("a")
		i.mu.Lock()
		for j, k := range []tile.WaterKind{tile.Sea, tile.Fresh, tile.Fresh} {
			p := ps[j]
			i.board.Tiles[p.Y*i.board.Config.Width+p.X] = tile.Tile{Terrain: tile.Water, WaterKind: k}
		}
		i.mu.Unlock()
		scoutOK(t, i.DiscoverTile("a", ps[1]))
		scoutOK(t, i.ScoutTile("a", ps[0]))
		if s, _ := i.Survival("a"); s.Found {
			t.Fatal(s)
		}
		if _, err := i.AssignWater("g", "a", 1, bindWater); err == nil {
			t.Fatal("sea water")
		}
		_, err := i.Explore("g", "a", 1, manualTarget(i, "a", ps[1]))
		scoutOK(t, err)
		waitScout(10 * time.Second)
		scoutOK(t, i.ScoutTile("a", ps[2]))
		if s, _ := i.Survival("a"); !s.Found || s.Source != ps[1] {
			t.Fatal(s)
		}
		if _, err := i.AssignWater("g", "a", 2, []byte(`{"character_id":"1"}`)); err == nil {
			t.Fatal("wrong role")
		}
		_, err = i.AssignWater("g", "a", 2, bindWater)
		scoutOK(t, err)
		if _, err = i.AssignWater("g", "a", 2, bindWater); err == nil || i.RemoveCharacter("a", "a:2") == nil || i.SetCharacterStatus("a", "a:2", character.Idle) == nil {
			t.Fatal("not permanent")
		}
		scoutOK(t, i.RemoveCharacter("a", "a:3"))
		scoutOK(t, i.ConcealRegion("a", ps[1:2]))
		s, _ := i.Survival("a")
		a, _ := i.Gameplay("a")
		if !s.Interrupted || a.Roster()[1].Status != character.Trapped || a.Attributes().Population.Production != 1 {
			t.Fatal(s, a.Roster())
		}
		waitScout(time.Minute)
		scoutOK(t, i.ConcealRegion("a", ps[1:2]))
		scoutOK(t, i.DiscoverTile("a", ps[1]))
		waitScout(2 * time.Minute)
		s, _ = i.Survival("a")
		w, _ := i.Wallet("a")
		if w.FoodDebt != 240 {
			t.Fatal("trapped worker consumption", w)
		}
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 240}))
		s, _ = i.Survival("a")
		if s.Shortages != survival.WaterShortage {
			t.Fatal(s)
		}
		scoutOK(t, i.Grant(visibility.Grant{Viewer: "b", Target: "a", Fields: visibility.WaterStatus | visibility.Famine, Source: visibility.Source{Kind: visibility.System, ID: "test"}}))
		v, _ := i.View("b", "a")
		if len(v.Fields) != 2 || v.Fields["water_status"] != "dehydrated" {
			t.Fatal(v)
		}
		approachReward(t, i, "a", ps[1])
		scoutOK(t, i.ScoutTile("a", ps[1]))
		s, _ = i.Survival("a")
		a, _ = i.Gameplay("a")
		if !s.Supplying() || s.Shortages != 0 || a.Roster()[1].Status != character.Working {
			t.Fatal(s)
		}
	})
}
func TestPhase4DFamine(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		findWater(t, i)
		waitScout(180 * time.Second)
		w, _ := i.Wallet("a")
		if w.Recruitment.Balance != 61 || w.FoodDebt != 390 {
			t.Fatal(w)
		}
		waitScout(5 * time.Second)
		s, _ := i.Survival("a")
		v, _ := i.ExplorationView("a")
		if s.Shortages != survival.FoodShortage|survival.WaterShortage || v.IntervalMS != 20000 || s.Permissions().Attack {
			t.Fatal(s, v)
		}
		_, err := i.Recruit("g", "a", 1, []byte(`{"profession":"production","cost":1,"quantity":1}`))
		scoutOK(t, err)
		if s.Interrupted {
			approachReward(t, i, "a", s.Source)
			scoutOK(t, i.ScoutTile("a", s.Source))
		}
		_, err = i.AssignWater("g", "a", 2, bindWater)
		scoutOK(t, err)
		s, _ = i.Survival("a")
		if s.Shortages != survival.FoodShortage {
			t.Fatal(s)
		}
		scoutOK(t, i.PauseRecruitment("a"))
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 390}))
		v, _ = i.ExplorationView("a")
		if v.IntervalMS != 10000 || v.RemainingMS != 7500 {
			t.Fatal(v)
		}
		waitScout(time.Second)
		w, _ = i.Wallet("a")
		if w.Recruitment.Balance != 60 {
			t.Fatal(w)
		}
		scoutOK(t, i.ResumeRecruitment("a"))
		waitScout(time.Second)
		w, _ = i.Wallet("a")
		if w.Recruitment.Balance != 61 {
			t.Fatal(w)
		}
	})
}
func TestPhase4DLateJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i, err := NewGameInstanceForRoom("i", "r")
		scoutOK(t, err)
		scoutOK(t, i.Start())
		defer i.Stop()
		time.Sleep(5 * time.Minute)
		_, err = i.Join("g", "r", "a")
		scoutOK(t, err)
		w, _ := i.Wallet("a")
		v, _ := i.ExplorationView("a")
		if w.Recruitment.Balance != 8 || v.RemainingMS != 10000 || !v.Paused {
			t.Fatal(w, v)
		}
	})
}
func TestPhase4DRecovery(t *testing.T) {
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
	p := findWater(t, i)
	cache.Set("game_match:i", "conflict")
	if _, err = i.AssignWater("g", "a", 1, bindWater); err != errSuperseded {
		t.Fatal(err)
	}
	s, _ := i.Survival("a")
	if s.WorkerID != "" || len(i.board.WaterWorkers) != 0 {
		t.Fatal("rollback")
	}
	cache.Set("game_match:i", i.saved)
	_, err = i.AssignWater("g", "a", 1, bindWater)
	scoutOK(t, err)
	scoutOK(t, i.ConcealRegion("a", []tile.Position{p}))
	before, _ := i.Survival("a")
	scoutOK(t, m.StopAll(context.Background()))
	n := load()
	defer n.StopAll(context.Background())
	j, err := n.GetInstance("i")
	scoutOK(t, err)
	after, _ := j.Survival("a")
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	if string(a) != string(b) || !after.Interrupted || len(j.board.WaterWorkers) != 1 {
		t.Fatal(string(a), string(b))
	}
	scoutOK(t, j.ScoutTile("a", p))
}
