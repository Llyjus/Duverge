package instance_test

import (
	"encoding/json"
	"fmt"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/instance"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/visibility"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func order6(i *instance.GameInstance, u string, seq uint64, id, k string, ids ...string) error {
	data := map[string]any{"battle_id": id}
	if k == "deployBattle" {
		data["character_ids"] = ids
	}
	b, _ := json.Marshal(data)
	_, err := i.BattleAction("g", u, seq, k, b)
	return err
}
func TestPhase6AImmediate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c")
		_, err := i.AddCharacter("a", character.Military, 5)
		productionOK(t, err)
		scoutBase6C(t, i, "a", "b")
		id, err := i.StartBattle("siege", "a", "b", 0)
		productionOK(t, err)
		task := i.GetTasksByOwner(scheduler.Battle, id)
		if len(task) != 1 || task[0].Due.Sub(time.Now()) != 15*time.Second || i.CancelTask(task[0].ID) == nil {
			t.Fatal(task)
		}
		if order6(i, "c", 1, id, "confirmBattle") == nil || order6(i, "a", 1, id, "deployBattle", "2") == nil {
			t.Fatal("illegal")
		}
		productionOK(t, order6(i, "a", 1, id, "deployBattle", "1"))
		productionOK(t, order6(i, "a", 2, id, "deployBattle", "4"))
		if i.RemoveCharacter("a", "a:4") == nil || i.SetCharacterStatus("a", "a:4", character.Working) == nil {
			t.Fatal("lock bypass")
		}
		productionOK(t, order6(i, "b", 1, id, "deployBattle", "1"))
		productionOK(t, order6(i, "a", 3, id, "confirmBattle"))
		if order6(i, "a", 4, id, "abandonBattle") == nil {
			t.Fatal("frozen")
		}
		productionOK(t, order6(i, "b", 2, id, "confirmBattle"))
		r, ok := i.BattleResult(id)
		if !ok || r.Losses != [2]int{1, 1} || r.Power != [2]character.Points{4000, 1000} || r.Winner != "a" || !r.At.Equal(time.Now()) || len(i.GetTasksByOwner(scheduler.Battle, id)) != 0 {
			t.Fatal(r)
		}
		if order6(i, "a", 4, id, "confirmBattle") == nil {
			t.Fatal("replay")
		}
		time.Sleep(11 * time.Second)
		synctest.Wait()
		for j, u := range []string{"a", "b"} {
			p, _ := i.Gameplay(u)
			w, _ := i.Wallet(u)
			if p.Attributes().Population.Military != 1-j || w.Resources[economy.Food-1] != [2]int64{360, 190}[j] {
				t.Fatal(u, p.Attributes(), w)
			}
		}
	})
}
func TestPhase6ALocks(t *testing.T) {
	i := gameplayMatch(t, "a", "b", "c")
	ids := []string{}
	for _, other := range []string{"b", "c"} {
		id, e := i.StartBattle("contest", "a", other, 0)
		productionOK(t, e)
		ids = append(ids, id)
	}
	done := make(chan int, 2)
	for j, id := range ids {
		go func() {
			if order6(i, "a", 1, id, "deployBattle", "1") != nil {
				done <- -1
			} else {
				done <- j
			}
		}()
	}
	a, b := <-done, <-done
	if (a < 0) == (b < 0) {
		t.Fatal(a, b)
	}
	win := max(a, b)
	if order6(i, "a", 2, ids[1-win], "deployBattle", "1") == nil {
		t.Fatal("double lock")
	}
	productionOK(t, i.CancelBattle(ids[win]))
	productionOK(t, order6(i, "a", 2, ids[1-win], "deployBattle", "1"))
	productionOK(t, order6(i, "a", 3, ids[1-win], "abandonBattle"))
	if i.RemoveCharacter("a", "a:1") != nil {
		t.Fatal("not released")
	}
}
func TestPhase6ARecruitAndTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b")
		productionOK(t, i.SetRecruitmentInterval("a", time.Second))
		id, e := i.StartBattle("contest", "a", "b", 0)
		productionOK(t, e)
		time.Sleep(time.Second)
		synctest.Wait()
		_, e = i.Recruit("g", "a", 1, []byte(`{"profession":"military","cost":1,"quantity":1}`))
		productionOK(t, e)
		productionOK(t, order6(i, "a", 2, id, "deployBattle", "4"))
		productionOK(t, order6(i, "b", 1, id, "deployBattle", "1"))
		time.Sleep(14 * time.Second)
		synctest.Wait()
		r, ok := i.BattleResult(id)
		if !ok || r.Winner != "" || r.Losses != [2]int{1, 1} {
			t.Fatal(r)
		}
		w, _ := i.Wallet("a")
		if w.Resources[0] != 261 || w.Recruitment.TotalSpent != 0 || w.Recruitment.Dedicated.Military != 0 {
			t.Fatal(w)
		}
	})
}
func TestPhase6AFamine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b")
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -300}))
		id, e := i.StartBattle("contest", "a", "b", 0)
		productionOK(t, e)
		productionOK(t, order6(i, "a", 1, id, "deployBattle", "1"))
		productionOK(t, order6(i, "a", 2, id, "confirmBattle"))
		productionOK(t, order6(i, "b", 1, id, "deployBattle", "1"))
		time.Sleep(15 * time.Second)
		synctest.Wait()
		r, ok := i.BattleResult(id)
		if !ok || r.Winner != "b" || r.Losses != [2]int{0, 1} {
			t.Fatal(r)
		}
		if _, e = i.StartBattle("contest", "a", "b", 0); e == nil {
			t.Fatal("hungry initiator")
		}
		scoutBase6C(t, i, "b", "a")
		_, e = i.AddCharacter("b", character.Military, 1)
		productionOK(t, e)
		next, e := i.StartBattle("siege", "b", "a", 0)
		productionOK(t, e)
		if order6(i, "a", 3, next, "deployBattle", "1") == nil {
			t.Fatal("hungry defender")
		}
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 30}))
		productionOK(t, order6(i, "a", 3, next, "deployBattle", "1"))
	})
}
func TestPhase6APrivate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c")
		id, e := i.StartBattle("contest", "a", "b", 0)
		productionOK(t, e)
		productionOK(t, i.Grant(visibility.Grant{Viewer: "b", Target: "a", Fields: visibility.All, Source: visibility.Source{Kind: visibility.Hero, ID: "lens"}}))
		fields := func(v, u string) string { view, _ := i.View(v, u); b, _ := json.Marshal(view.Fields); return string(b) }
		before := fields("b", "a") + fields("b", "b") + fields("c", "c")
		productionOK(t, order6(i, "a", 1, id, "deployBattle", "1"))
		if before != fields("b", "a")+fields("b", "b")+fields("c", "c") {
			t.Fatal("leak")
		}
		_, e = i.Reconnect("other", "a")
		productionOK(t, e)
		var own []string
		i.EnableViews("a", "other", func(d instance.Delivery) {
			if d.Topic == "privateStateUpdate" {
				own = append(own, string(d.Payload))
			}
		})
		synctest.Wait()
		if len(own) != 1 || !strings.Contains(own[0], fmt.Sprintf(`"battle_id":%q`, id)) || !strings.Contains(own[0], `"character_ids":["1"]`) {
			t.Fatal(own)
		}
		if order6(i, "a", 2, id, "confirmBattle") == nil {
			t.Fatal("old gateway")
		}
	})
}

func TestPhase6ASimultaneousConfirmations(t *testing.T) {
	i := gameplayMatch(t, "a", "b", "c")
	_, e := i.AddCharacter("a", character.Military, 5)
	productionOK(t, e)
	x, e := i.StartBattle("contest", "a", "b", 0)
	productionOK(t, e)
	scoutBase6C(t, i, "a", "c")
	y, e := i.StartBattle("siege", "a", "c", 0)
	productionOK(t, e)
	productionOK(t, order6(i, "a", 1, x, "deployBattle", "1"))
	productionOK(t, order6(i, "a", 2, y, "deployBattle", "4"))
	productionOK(t, order6(i, "b", 1, x, "deployBattle", "1"))
	done := make(chan error, 2)
	go func() { done <- order6(i, "a", 3, x, "confirmBattle") }()
	go func() { done <- order6(i, "b", 2, x, "confirmBattle") }()
	productionOK(t, <-done)
	productionOK(t, <-done)
	if r, ok := i.BattleResult(x); !ok || r.Losses != [2]int{1, 1} || r.Winner != "" {
		t.Fatal(r)
	}
	if i.RemoveCharacter("a", "a:4") == nil {
		t.Fatal("second army unlocked")
	}
	productionOK(t, order6(i, "a", 4, y, "confirmBattle"))
	productionOK(t, order6(i, "c", 1, y, "abandonBattle"))
	if r, ok := i.BattleResult(y); !ok || r.Power[0] != 4000 || r.Winner != "a" {
		t.Fatal(r)
	}
}

func TestParallelBattleElimination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c")
		_, err := i.AddCharacter("a", character.Military, 1)
		productionOK(t, err)
		scoutBase6C(t, i, "a", "b")
		siege, err := i.StartBattle("siege", "a", "b", 0)
		productionOK(t, err)
		contest, err := i.StartBattle("contest", "c", "a", 0)
		productionOK(t, err)
		other, err := i.StartBattle("contest", "b", "c", 0)
		productionOK(t, err)
		productionOK(t, order6(i, "a", 1, siege, "deployBattle", "1"))
		productionOK(t, order6(i, "b", 1, siege, "deployBattle", "1"))
		if order6(i, "a", 2, contest, "deployBattle", "4", "1") == nil {
			t.Fatal("attacker reused in defense")
		}
		productionOK(t, order6(i, "a", 2, contest, "deployBattle", "4"))
		productionOK(t, order6(i, "c", 1, contest, "deployBattle", "1"))
		time.Sleep(10 * time.Second)
		synctest.Wait()
		productionOK(t, i.TransitionPlayer("a", player.Eliminated))
		for _, id := range []string{siege, contest} {
			if len(i.GetTasksByOwner(scheduler.Battle, id)) != 0 {
				t.Fatal("orphaned battle", id)
			}
		}
		productionOK(t, order6(i, "b", 2, other, "deployBattle", "1"))
		productionOK(t, order6(i, "c", 2, other, "deployBattle", "1"))
		time.Sleep(5 * time.Second)
		synctest.Wait()
		for _, id := range []string{siege, contest} {
			if _, ok := i.BattleResult(id); ok {
				t.Fatal("cancelled battle settled", id)
			}
		}
		if r, ok := i.BattleResult(other); !ok || r.Losses != [2]int{1, 1} {
			t.Fatal("unrelated contest", r)
		}
	})
}
