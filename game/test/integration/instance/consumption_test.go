package instance

import (
	"context"
	"encoding/json"
	"fmt"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/player"
	"game/internal/survival"
	"game/internal/visibility"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func food5b(t *testing.T, i *GameInstance, user string, stock, debt int64) {
	t.Helper()
	w, ok := i.Wallet(user)
	s, _ := i.Survival(user)
	if !ok || w.Resources[0] != stock || w.FoodDebt != debt || (s.Shortages&survival.FoodShortage != 0) != (debt != 0) {
		t.Fatal(user, w, s)
	}
}
func TestPhase5BDebt(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		waitScout(50 * time.Second)
		food5b(t, i, "a", 0, 0)
		waitScout(10 * time.Second)
		food5b(t, i, "a", 0, 30)
		if w, _ := i.Wallet("a"); w.Recruitment.Balance != 61 {
			t.Fatal(w)
		}
		waitScout(20 * time.Second)
		food5b(t, i, "a", 0, 90)
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 40}))
		food5b(t, i, "a", 0, 50)
		if err := i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 50}, economy.Change{Resource: economy.Food, Delta: -1}); err == nil {
			t.Fatal("spent repayment")
		}
		food5b(t, i, "a", 0, 50)
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 50}))
		food5b(t, i, "a", 0, 0)
		waitScout(time.Second)
		if w, _ := i.Wallet("a"); w.Recruitment.Balance != 62 {
			t.Fatal(w)
		}
		waitScout(9 * time.Second)
		food5b(t, i, "a", 0, 30)
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 37}))
		food5b(t, i, "a", 7, 0)
	})
}
func TestPhase5BSameDeadlineAndProduction(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -150}))
		scoutOK(t, i.AssignProducer("a", "a:2", farm5(t, i, "a")))
		waitScout(20 * time.Second)
		food5b(t, i, "a", 0, 30)
		// Enough to pay the old debt, but only 15 remains for this period.
		scoutOK(t, i.SetProductionEfficiency("a", "a:2", 300))
		waitScout(10 * time.Second)
		food5b(t, i, "a", 0, 15)
		if w, _ := i.Wallet("a"); w.Recruitment.Balance != 11 {
			t.Fatal(w)
		}
		waitScout(10 * time.Second)
		food5b(t, i, "a", 0, 0)
		scoutOK(t, i.SetProductionInterval("a", 5*time.Second))
		waitScout(5 * time.Second)
		food5b(t, i, "a", 45, 0)
	})
}
func TestPhase5BPopulationAndIntervals(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		waitScout(4 * time.Second)
		c, err := i.AddCharacter("a", character.Production, 5)
		scoutOK(t, err)
		_, err = i.AddCharacter("a", character.Military, 1)
		scoutOK(t, err)
		waitScout(4 * time.Second)
		scoutOK(t, i.RemoveCharacter("a", c.ID))
		waitScout(2 * time.Second)
		food5b(t, i, "a", 110, 0)
		scoutOK(t, i.SetCharacterConsumption("a", "a:1", 0))
		scoutOK(t, i.SetCharacterConsumption("a", "a:2", 150))
		scoutOK(t, i.AddConsumptionModifier("a", "skill", 50))
		waitScout(4 * time.Second)
		scoutOK(t, i.SetConsumptionInterval("a", 5*time.Second))
		if d, ok := i.GetConsumptionInterval("a"); !ok || d != 5*time.Second {
			t.Fatal(d)
		}
		if f, err := i.GetConsumptionProgress("a"); err != nil || f != 0.4 {
			t.Fatal(f, err)
		}
		waitScout(3 * time.Second)
		food5b(t, i, "a", 92, 0)
		food5b(t, i, "b", 120, 0)
		scoutOK(t, i.RemoveConsumptionModifier("a", "skill"))
		scoutOK(t, i.SetBaseFoodConsumption("a", 0))
		waitScout(5 * time.Second)
		food5b(t, i, "a", 92, 0)
		if i.SetConsumptionInterval("a", 0) == nil || i.SetCharacterConsumption("a", "b:1", 200) == nil || i.CancelTask(consumptionPrefix+"a") == nil {
			t.Fatal("invalid override")
		}
		scoutOK(t, i.TransitionPlayer("a", player.Eliminated))
		if _, ok := i.GetTask(consumptionPrefix + "a"); ok {
			t.Fatal("eliminated upkeep")
		}
	})
}
func TestPhase5BWaterAndDebt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a")
		defer i.Stop()
		findWater(t, i)
		time.Sleep(180 * time.Second)
		_, err := i.Reconnect("g", "a")
		scoutOK(t, err)
		food5b(t, i, "a", 0, 240)
		s, _ := i.Survival("a")
		if s.Shortages != survival.WaterShortage|survival.FoodShortage {
			t.Fatal(s)
		}
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 240}))
		if s.Interrupted {
			approachReward(t, i, "a", s.Source)
			scoutOK(t, i.ScoutTile("a", s.Source))
		}
		s, _ = i.Survival("a")
		if s.Shortages != survival.WaterShortage {
			t.Fatal("mere scouting rescued water", s)
		}
		_, err = i.AssignWater("g", "a", 1, bindWater)
		scoutOK(t, err)
		s, _ = i.Survival("a")
		if s.Shortages != 0 || !s.Supplying() {
			t.Fatal(s)
		}
	})
}
func TestPhase5BGrants(t *testing.T) {
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	scoutOK(t, i.AssignProducer("b", "b:2", farm5(t, i, "b")))
	own, _ := i.View("b", "b")
	if own.Fields["food_consumption"] != (foodRate{30, 10000}) || own.Fields["food_production"] != (foodRate{15, 10000}) {
		t.Fatal(own)
	}
	for bit, key := range map[visibility.Mask]string{visibility.FoodDebt: "food_debt", visibility.FoodProduction: "food_production", visibility.FoodConsumption: "food_consumption"} {
		source := visibility.Source{Kind: visibility.System, ID: key}
		scoutOK(t, i.Grant(visibility.Grant{Viewer: "a", Target: "b", Source: source, Fields: bit}))
		v, _ := i.View("a", "b")
		if len(v.Fields) != 1 || v.Fields[key] != own.Fields[key] {
			t.Fatal(v)
		}
		scoutOK(t, i.Revoke("a", "b", source))
		if v, _ = i.View("a", "b"); len(v.Fields) != 0 {
			t.Fatal(v)
		}
	}
}
func TestPhase5BZeroAndLateJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a")
		defer i.Stop()
		for _, id := range []string{"a:1", "a:2", "a:3"} {
			scoutOK(t, i.RemoveCharacter("a", id))
		}
		time.Sleep(71 * time.Second)
		_, err := i.Join("g", "r", "b")
		staffFixture(t, i, "b")
		scoutOK(t, err)
		food5b(t, i, "a", 300, 0)
		food5b(t, i, "b", 300, 0)
		time.Sleep(9 * time.Second)
		_, err = i.Join("g", "r", "b")
		scoutOK(t, err)
		food5b(t, i, "b", 300, 0)
		time.Sleep(time.Second)
		_, err = i.Reconnect("g", "b")
		scoutOK(t, err)
		food5b(t, i, "b", 270, 0)
	})
}
func TestPhase5BRecovery(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a")
	defer i.Stop()
	i.db = db
	scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -300}))
	task, _ := i.GetTask(consumptionPrefix + "a")
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if _, _, err := i.stepLocked(false, task.Due); err != errSuperseded {
		t.Fatal(err)
	}
	food5b(t, i, "a", 0, 0)
	if r, _ := i.GetTask(task.ID); !r.Due.Equal(task.Due) {
		t.Fatal("partial tick")
	}
	cache.Set("game_match:i", saved)
	_, _, err := i.stepLocked(false, task.Due.Add(20*time.Second))
	scoutOK(t, err)
	food5b(t, i, "a", 0, 90)
	m := NewTimedManager(0, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	scoutOK(t, m.Recover(t.Context(), db))
	j, err := m.GetInstance("i")
	scoutOK(t, err)
	food5b(t, j, "a", 0, 90)
	if r, _ := j.GetTask(task.ID); !r.Due.Equal(task.Due.Add(30 * time.Second)) {
		t.Fatal("duplicate debit", r)
	}
	scoutOK(t, j.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 90}))
	food5b(t, j, "a", 0, 0)
	var cp checkpoint
	scoutOK(t, json.Unmarshal([]byte(i.saved), &cp))
	w := cp.Private.Wallets["a"]
	w.Resources[0] = 1
	cp.Private.Wallets["a"] = w
	i.private = *cp.Private
	if i.restoreConsumption(time.Now(), map[string]bool{}) == nil {
		t.Fatal("accepted simultaneous debt and stock")
	}
}
func TestPhase5BManyMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		matches := make([]*GameInstance, 32)
		for n := range matches {
			id := fmt.Sprint(n)
			i, err := m.CreateInstanceForRoom(id, "r"+id)
			scoutOK(t, err)
			for _, u := range []string{"a", "b", "c", "d"} {
				_, err = i.Join("g", "r"+id, u)
				staffFixture(t, i, u)
				scoutOK(t, err)
			}
			matches[n] = i
		}
		waitScout(120 * time.Second)
		for _, i := range matches {
			for _, u := range []string{"a", "b", "c", "d"} {
				food5b(t, i, u, 0, 60)
			}
		}
	})
}
