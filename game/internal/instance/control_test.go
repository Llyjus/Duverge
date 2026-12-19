package instance

import (
	"context"
	"encoding/json"
	"fmt"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/tile"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"testing/synctest"
	"time"
)

func shared6(t *testing.T, i *GameInstance, p tile.Position, users ...string) {
	t.Helper()
	for _, u := range users {
		if i.knowledge[u].Fog.Knowledge(p) != fog.Scouted {
			approachReward(t, i, u, p)
			scoutOK(t, i.ScoutTile(u, p))
		}
	}
}
func payload6(i *GameInstance, u string, p tile.Position, rev uint64) []byte {
	r, _ := i.knowledge[u].Fog.Relative(p)
	return fmt.Appendf(nil, `{"x":%d,"y":%d,"character_id":"2","tile_revision":%d}`, r.X, r.Y, rev)
}
func fight6(i *GameInstance, u, k string, seq uint64) error {
	data := `{"battle_id":"1"}`
	if k == "deployBattle" {
		data = `{"battle_id":"1","character_ids":["1"]}`
	}
	_, e := i.BattleAction("g", u, seq, k, []byte(data))
	return e
}
func TestPhase6BConcurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		users := []string{"a", "b", "c", "d"}
		i := eventMatch(t, users...)
		defer i.Stop()
		p := farm5(t, i, "a")
		shared6(t, i, p, users...)
		start := make(chan struct{})
		done := make(chan error, 4)
		for _, u := range users {
			data := payload6(i, u, p, 1)
			go func() { <-start; _, e := i.ProductionAction("g", u, 1, "assignProduction", data); done <- e }()
		}
		close(start)
		wins := 0
		for range users {
			if <-done == nil {
				wins++
			}
		}
		c := i.private.Controls[i.cell(p)]
		if wins != 2 || c.Battle == "" || len(i.private.Battles.Active) != 1 {
			t.Fatal(wins, c)
		}
		for _, u := range users {
			if _, e := i.ProductionAction("g", u, i.players[u].Sequence+1, "contestResource", payload6(i, u, p, 3)); e == nil {
				t.Fatal("third entry")
			}
		}
		if i.RemoveCharacter(c.Challenger, c.Worker) == nil || i.AssignProducer(c.Challenger, c.Worker, farm5(t, i, c.Challenger)) == nil {
			t.Fatal("challenger unlocked")
		}
		w := i.private.Events.Sites[i.cell(p)]
		if i.RecallProducer(w.OwnerID, p) == nil {
			t.Fatal("defender unlocked")
		}
		time.Sleep(DefaultBattleWindow)
		scoutOK(t, i.flushResources(time.Now()))
		state, _, owner, until := i.controlAt(i.cell(p), time.Now())
		if state != "unclaimed" || owner != "" || !until.IsZero() || i.reservedProducer(c.Worker) {
			t.Fatal(state)
		}
		scoutOK(t, i.AssignProducer("a", "a:2", p))
	})
}

func TestPhase6BWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c")
		defer i.Stop()
		p := farm5(t, i, "a")
		shared6(t, i, p, "b")
		_, e := i.ProductionAction("g", "a", 1, "assignProduction", payload6(i, "a", p, 1))
		scoutOK(t, e)
		shared6(t, i, p, "c")
		for _, u := range []string{"b", "c"} {
			if _, e := i.ProductionAction("g", u, 1, "assignProduction", payload6(i, u, p, 2)); e == nil {
				t.Fatal("occupied")
			}
		}
		if _, e := i.ProductionAction("g", "c", 1, "assignProduction", payload6(i, "c", p, 1)); e == nil {
			t.Fatal("new scout used prior version")
		}
		time.Sleep(501 * time.Millisecond)
		if _, e := i.ProductionAction("g", "b", 1, "assignProduction", payload6(i, "b", p, 1)); e == nil {
			t.Fatal("late auto contest")
		}
		_, e = i.ProductionAction("g", "b", 1, "contestResource", payload6(i, "b", p, 2))
		scoutOK(t, e)
		scoutOK(t, fight6(i, "b", "deployBattle", 2))
		scoutOK(t, fight6(i, "a", "deployBattle", 2))
		scoutOK(t, i.ConcealRegion("a", []tile.Position{p}))
		for _, u := range []string{"a", "b"} {
			if i.battleLocked(u+":1") || i.gameplay[u].Attributes().Population.Military != 1 {
				t.Fatal("fog casualties")
			}
		}
		if i.private.Controls[i.cell(p)].Battle != "" || i.reservedProducer("b:2") {
			t.Fatal("fog left battle")
		}
		m, _ := i.MapView("a")
		for _, v := range m.Tiles {
			if v.Knowledge != fog.Scouted && (v.Control != "" || v.TileRevision != 0 || v.Occupied || v.MineOwner || v.ProtectedUntil != 0) {
				t.Fatal("fog leak", v)
			}
		}
		for _, ch := range i.gameplay["a"].Roster() {
			if ch.ID == "a:2" && ch.Status != character.Trapped {
				t.Fatal(ch)
			}
		}
	})
}
func TestPhase6BProtection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b")
		defer i.Stop()
		p := farm5(t, i, "a")
		shared6(t, i, p, "b")
		scoutOK(t, i.SetBaseFoodConsumption("a", 0))
		scoutOK(t, i.SetProductionInterval("a", 8*time.Second))
		start := time.Now()
		scoutOK(t, i.AssignProducer("a", "a:2", p))
		time.Sleep(4 * time.Second)
		_, e := i.ProductionAction("g", "b", 1, "contestResource", payload6(i, "b", p, 2))
		scoutOK(t, e)
		scoutOK(t, fight6(i, "a", "deployBattle", 1))
		time.Sleep(DefaultBattleWindow)
		scoutOK(t, i.flushResources(time.Now()))
		n := i.cell(p)
		state, _, u, d := i.controlAt(n, time.Now())
		if state != "protected" || u != "a" || d.Sub(start) != 84*time.Second {
			t.Fatal(state, u, d.Sub(start))
		}
		balance5(t, i, "a", economy.Food, 150)
		time.Sleep(5 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		balance5(t, i, "a", economy.Food, 150)
		time.Sleep(8 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		balance5(t, i, "a", economy.Food, 165)
		scoutOK(t, i.SetProductionInterval("a", 5*time.Second))
		scoutOK(t, i.RecallProducer("a", p))
		if _, e = i.ProductionAction("g", "b", 2, "contestResource", payload6(i, "b", p, 5)); e == nil {
			t.Fatal("protected contest")
		}
		scoutOK(t, i.AssignProducer("a", "a:2", p))
		scoutOK(t, i.RecallProducer("a", p))
		time.Sleep(52*time.Second - time.Millisecond)
		if i.AssignProducer("b", "b:2", p) == nil {
			t.Fatal("early unlock")
		}
		time.Sleep(time.Millisecond)
		scoutOK(t, i.AssignProducer("b", "b:2", p))
		if _, ok := i.tasks.Get(protectionTask); ok {
			t.Fatal("stale timer")
		}
	})
}
func TestPhase6BCheckpoint(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	p := findMine(t, i)
	shared6(t, i, p, "a", "b")
	i.db = db
	scoutOK(t, i.AssignProducer("a", "a:2", p))
	_, e := i.ProductionAction("g", "b", 1, "contestResource", payload6(i, "b", p, 2))
	scoutOK(t, e)
	scoutOK(t, fight6(i, "b", "deployBattle", 2))
	scoutOK(t, fight6(i, "b", "confirmBattle", 3))
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if fight6(i, "a", "abandonBattle", 1) == nil {
		t.Fatal("conflict")
	}
	n := i.cell(p)
	if i.board.Tiles[n].Occupant.OwnerID != "a" || !i.reservedProducer("b:2") || i.players["a"].Sequence != 0 {
		t.Fatal("partial rollback")
	}
	cache.Set("game_match:i", saved)
	load := func() (*Manager, *GameInstance) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		scoutOK(t, m.Recover(t.Context(), db))
		j, e := m.GetInstance("i")
		scoutOK(t, e)
		return m, j
	}
	m, j := load()
	defer m.StopAll(context.Background())
	if j.RemoveCharacter("b", "b:2") == nil {
		t.Fatal("lock lost")
	}
	scoutOK(t, fight6(j, "a", "abandonBattle", 1))
	deadline, _ := j.GetTask(protectionTask)
	result, ok := j.BattleResult("1")
	if !ok || deadline.Due.Sub(result.At) != time.Minute || result.Winner != "b" {
		t.Fatal(result, deadline)
	}
	scoutOK(t, m.StopAll(context.Background()))
	m2, k := load()
	defer m2.StopAll(context.Background())
	at, _ := k.GetTask(protectionTask)
	if !at.Due.Equal(deadline.Due) || k.RecallProducer("a", p) == nil {
		t.Fatal(at)
	}
	scoutOK(t, k.RecallProducer("b", p))
}
func TestPhase6BRedis(t *testing.T) {
	_, i, cache, _ := memoryFixture(t)
	for _, u := range []string{"a", "b"} {
		_, e := i.Join("g", "r", u)
		staffFixture(t, i, u)
		scoutOK(t, e)
	}
	p := farm5(t, i, "a")
	shared6(t, i, p, "b")
	before := cache.CommandCount()
	for j := 1; j <= 20; j++ {
		scoutOK(t, i.AssignProducer("a", "a:2", p))
		_, e := i.ProductionAction("g", "b", uint64(2*j-1), "contestResource", sitePayload(i, "b", p, "2"))
		scoutOK(t, e)
		data, _ := json.Marshal(map[string]string{"battle_id": fmt.Sprint(j)})
		for _, u := range []string{"a", "b"} {
			seq := uint64(j)
			if u == "b" {
				seq *= 2
			}
			_, e := i.BattleAction("g", u, seq, "abandonBattle", data)
			scoutOK(t, e)
		}
	}
	if cache.CommandCount() != before {
		t.Fatal("unexpected Redis commands")
	}
}
