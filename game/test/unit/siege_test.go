package instance_test

import (
	"game/internal/battle"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/player"
	"game/internal/settlement"
	"math"
	"testing"
)

func TestSiegeDamage(t *testing.T) {
	for _, tc := range []struct {
		attack, defense character.Points
		hp, want        int
	}{
		{999, 1000, 10, 0}, {1999, 1000, 10, 0}, {2000, 1000, 10, 1}, {3999, 1000, 10, 2},
		{math.MaxInt64, 0, 3, 3}, {math.MaxInt64, math.MinInt64, 10, 10}, {5000, 0, -1, 0},
	} {
		if got := settlement.Damage(tc.attack, tc.defense, tc.hp); got != tc.want {
			t.Errorf("%+v got %d", tc, got)
		}
	}
}

func TestSiegeLoot(t *testing.T) {
	stock := economy.Inventory{math.MaxInt64, 19, 7, 1, 2, 3, 4}
	for damage, want := range map[int]economy.Inventory{
		-1: {}, 0: {}, 1: {math.MaxInt64 / 10, 1, 0}, 3: {2767011611056432742, 5, 2},
		5: {math.MaxInt64 / 2, 9, 3}, math.MaxInt: {math.MaxInt64 / 2, 9, 3},
	} {
		if got := settlement.Loot(stock, damage, false); got != want {
			t.Errorf("damage %d got %v want %v", damage, got, want)
		}
	}
	if got := settlement.Loot(stock, 1, true); got != stock {
		t.Fatal(got)
	}
}

func TestSiegeBase(t *testing.T) {
	s := playerWithEachProfession(t)
	cp := s.Snapshot()
	cp.Status = player.Eliminated
	if _, err := player.Restore(cp); err != nil {
		t.Fatal(err)
	}
	cp.Status = player.Active
	for _, hp := range []int{-1, 0, player.InitialHP + 1} {
		cp.BaseHP = hp
		if _, err := player.Restore(cp); err == nil {
			t.Fatalf("restored active HP %d", hp)
		}
	}
	if s.DamageBase(-1) == nil || s.DamageBase(0) != nil || s.BaseHP() != player.InitialHP {
		t.Fatal(s.BaseHP())
	}
	if err := s.DamageBase(1); err != nil || s.Status() != player.Active || s.BaseHP() != player.InitialHP-1 {
		t.Fatal(s.BaseHP(), err)
	}
	for _, amount := range []int{s.BaseHP(), math.MaxInt} {
		next := s
		if err := next.DamageBase(amount); err != nil {
			t.Fatal(err)
		}
		for _, status := range []player.Status{player.Eliminated, player.Finished} {
			if status == player.Finished {
				if err := next.Transition(status); err != nil {
					t.Fatal(err)
				}
			}
			restored, err := player.Restore(next.Snapshot())
			if err != nil || restored.BaseHP() != 0 || restored.Status() != status || restored.DamageBase(0) == nil {
				t.Fatal(status, err)
			}
		}
	}
}

func TestSiegeStats(t *testing.T) {
	s := playerWithEachProfession(t)
	if s.SetBaseStats(15, 1000) != nil || s.BaseHP() != 10 || s.RepairBase(math.MaxInt) != nil || s.BaseHP() != 15 {
		t.Fatal(s.BaseHP())
	}
	copy, err := player.Restore(s.Snapshot())
	if err != nil || copy.MaxBaseHP() != 15 || copy.BaseDefense() != 1000 {
		t.Fatal(err)
	}
	if copy.DamageBase(15) != nil || copy.RepairBase(1) == nil {
		t.Fatal("revival")
	}
}

func TestSiegeAttackPayload(t *testing.T) {
	if p, e := battle.ParseAttack([]byte(`{"y":0,"x":-4}`)); e != nil || p.X != -4 || p.Y != 0 {
		t.Fatal(p, e)
	}
	for _, data := range []string{`{"x":0}`, `{"x":1,"x":2,"y":0}`, `{"x":1.0,"y":0}`, `{"x":null,"y":0}`, `{"x":1,"y":0,"target_id":"b"}`, `{"x":1,"y":0}{}`} {
		if _, e := battle.ParseAttack([]byte(data)); e == nil {
			t.Fatal(data)
		}
	}
}
