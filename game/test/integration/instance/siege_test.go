package instance

import (
	"context"
	"fmt"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/player"
	"game/internal/scheduler"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"testing/synctest"
	"time"
)

func target6C(t *testing.T, i *GameInstance, a, b string) []byte {
	t.Helper()
	p, _ := i.BasePosition(b)
	shared6(t, i, p, a)
	q, _ := i.knowledge[a].Fog.Relative(p)
	return fmt.Appendf(nil, `{"x":%d,"y":%d}`, q.X, q.Y)
}
func TestPhase6CConcurrent(t *testing.T) {
	i := eventMatch(t, "a", "b", "c", "d")
	defer i.Stop()
	start := make(chan struct{})
	done := make(chan error, 3)
	for _, u := range []string{"a", "c", "d"} {
		data := target6C(t, i, u, "b")
		go func() { <-start; _, e := i.AttackBase("g", u, 1, data); done <- e }()
	}
	close(start)
	accepted := 0
	for range 3 {
		if <-done == nil {
			accepted++
		}
	}
	if accepted != 1 || len(i.private.Battles.Active) != 1 {
		t.Fatal(accepted)
	}
	scoutOK(t, i.CancelBattle("1"))
	if i.underAttack("b") {
		t.Fatal("stale attack")
	}
}
func TestPhase6CTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b")
		defer i.Stop()
		p := farm5(t, i, "b")
		scoutOK(t, i.AssignProducer("b", "b:2", p))
		scoutOK(t, i.SetCharacterModifier("a", "a:1", 5900))
		scoutOK(t, i.ApplyResources("b", economy.Change{Resource: economy.OriginOre, Delta: 31}, economy.Change{Resource: economy.CrystalOre, Delta: 9}, economy.Change{Resource: economy.ManaStone, Delta: 3}))
		data := target6C(t, i, "a", "b")
		_, e := i.AttackBase("g", "a", 1, data)
		scoutOK(t, e)
		scoutOK(t, fight6(i, "a", "deployBattle", 2))
		time.Sleep(DefaultBattleWindow)
		if _, e = i.BattleAction("g", "a", 3, "confirmBattle", []byte(`{"battle_id":"1"}`)); e == nil {
			t.Fatal("late commit")
		}
		r, ok := i.BattleResult("1")
		if !ok || r.Loot != (economy.Inventory{142, 15, 4}) || i.gameplay["b"].BaseHP() != 4 {
			t.Fatal(r, i.gameplay["b"].BaseHP())
		}
		balance5(t, i, "a", economy.Food, 412)
		balance5(t, i, "b", economy.Food, 143)
		balance5(t, i, "b", economy.ManaStone, 3)
		if _, e = i.AttackBase("g", "a", 3, data); e == nil {
			t.Fatal("shield ignored")
		}
		if tsk, ok := i.GetTask(shieldPrefix + "b"); !ok || tsk.Due.Sub(r.At) != time.Minute {
			t.Fatal(tsk)
		}
	})
}
func TestPhase6CEliminationAndRecovery(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b", "c")
	defer i.Stop()
	data := target6C(t, i, "a", "b")
	other := target6C(t, i, "b", "c")
	p := farm5(t, i, "b")
	scoutOK(t, i.AssignProducer("b", "b:2", p))
	scoutOK(t, i.SetCharacterModifier("a", "a:1", 14000))
	for id := economy.OriginOre; id <= economy.ManaStone; id++ {
		scoutOK(t, i.ApplyResources("b", economy.Change{Resource: id, Delta: int64(id)}))
	}
	i.db = db
	_, e := i.AttackBase("g", "a", 1, data)
	scoutOK(t, e)
	_, e = i.AttackBase("g", "b", 1, other)
	scoutOK(t, e)
	scoutOK(t, fight6(i, "a", "deployBattle", 2))
	scoutOK(t, fight6(i, "a", "confirmBattle", 3))
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if fight6(i, "b", "abandonBattle", 2) == nil {
		t.Fatal("write conflict")
	}
	if i.gameplay["b"].BaseHP() != 10 || !i.underAttack("c") || !i.battleLocked("a:1") || i.board.Tiles[i.cell(p)].Occupant.OwnerID != "b" {
		t.Fatal("partial rollback")
	}
	balance5(t, i, "a", economy.Food, 300)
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
	scoutOK(t, fight6(j, "b", "abandonBattle", 2))
	if fight6(j, "b", "abandonBattle", 2) == nil {
		t.Fatal("replayed")
	}
	scoutOK(t, m.StopAll(context.Background()))
	m2, k := restore()
	defer m2.StopAll(context.Background())
	s, _ := k.Gameplay("b")
	if s.Status() != player.Eliminated || s.BaseHP() != 0 {
		t.Fatal(s.Status(), s.BaseHP())
	}
	if len(k.GetTasksByOwner(scheduler.Player, "b")) != 0 || len(k.GetTasksByOwner(scheduler.Battle, "2")) != 0 {
		t.Fatal("orphaned tasks")
	}
	wa, _ := k.Wallet("a")
	wb, _ := k.Wallet("b")
	if wa.Resources != (economy.Inventory{600, 2, 3, 4, 5, 6, 7}) || wb.Resources != (economy.Inventory{}) {
		t.Fatal(wa, wb)
	}
	if _, e := k.Move("g", "b", 3, "move", []byte(`{"dx":1}`)); e == nil {
		t.Fatal("eliminated move")
	}
	if _, e := k.AddCharacter("b", character.Military, 1); e == nil {
		t.Fatal("eliminated recruit")
	}
	if _, e := k.Reconnect("g", "b"); e != nil {
		t.Fatal(e)
	}
	if _, e := k.AttackBase("g", "a", 4, data); e == nil {
		t.Fatal("destroyed target")
	}
	if m, ok := k.MapView("a"); !ok {
		t.Fatal("no map")
	} else {
		for _, x := range m.Tiles {
			if x.BaseStatus == "destroyed" {
				return
			}
		}
		t.Fatal("missing destroyed base")
	}
}

func TestPhase6CShieldRecovery(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	data := target6C(t, i, "a", "b")
	i.db = db
	_, e := i.AttackBase("g", "a", 1, data)
	scoutOK(t, e)
	scoutOK(t, fight6(i, "a", "abandonBattle", 2))
	scoutOK(t, fight6(i, "b", "abandonBattle", 1))
	before, ok := i.GetTask(shieldPrefix + "b")
	if !ok || i.gameplay["b"].BaseHP() != 10 {
		t.Fatal(before)
	}
	m := NewTimedManager(0, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	scoutOK(t, m.Recover(t.Context(), db))
	j, e := m.GetInstance("i")
	scoutOK(t, e)
	after, ok := j.GetTask(shieldPrefix + "b")
	if !ok || !before.Due.Equal(after.Due) {
		t.Fatal(after)
	}
	if _, e := j.AttackBase("g", "a", 3, data); e == nil {
		t.Fatal("shield lost")
	}
}
