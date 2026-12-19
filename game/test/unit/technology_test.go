package instance_test

import (
	"encoding/json"
	"game/internal/economy"
	"game/internal/technology"
	"reflect"
	"testing"
	"time"
)

func TestTechnologyProgression(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	for _, mana := range []bool{false, true} {
		var state technology.State
		stock := economy.Inventory{150, 180, 75, 1, 1, 1, 3}
		want := stock
		for i, material := range []string{"", "tier1_core", "tier2_core", "tier3_core"} {
			level := i + 1
			want[economy.OriginOre-1] -= []int64{30, 30, 60, 60}[i]
			want[economy.CrystalOre-1] -= []int64{0, 15, 30, 30}[i]
			if i > 0 {
				if mana {
					material = "mana_stone"
					want[economy.ManaStone-1]--
				} else {
					want[2+i]--
				}
			}
			before := state.Clone()
			next, left, err := state.Advance(stock, level, material, at)
			if err != nil || left != want || !next.Valid() || next.Level != level || next.History[i] != (technology.Upgrade{Level: level, Material: material, At: at}) {
				t.Fatalf("level %d mana %t: %+v %v %v", level, mana, next, left, err)
			}
			if !reflect.DeepEqual(before, state) {
				t.Fatal("input mutated")
			}
			if i > 0 {
				next.History[0].Level = 99
				if state.History[0].Level != 1 {
					t.Fatal("shared history")
				}
				next.History[0].Level = 1
			}
			state, stock = next, left
		}
		data, err := json.Marshal(state)
		var restored technology.State
		if err != nil || json.Unmarshal(data, &restored) != nil || !reflect.DeepEqual(state, restored) {
			t.Fatal("round trip failed")
		}
		rejectTechnology(t, state, economy.Inventory{150, 180, 75, 1, 1, 1, 3}, 5, "mana_stone", at)
	}
}

func rejectTechnology(t *testing.T, s technology.State, stock economy.Inventory, level int, m string, at time.Time) {
	t.Helper()
	saved := s.Clone()
	got, left, err := s.Advance(stock, level, m, at)
	if err == nil || left != stock || !reflect.DeepEqual(saved, s) || !reflect.DeepEqual(saved, got) {
		t.Fatalf("non-atomic rejection of level %d %q with %v: %+v %v %v", level, m, stock, got, left, err)
	}
}

func TestTechnologyRejections(t *testing.T) {
	at := time.Unix(100, 0)
	full := economy.Inventory{0, 60, 30, 1, 1, 1, 1}
	var zero technology.State
	if !zero.Valid() {
		t.Fatal("invalid zero")
	}
	for _, level := range []int{-1, 0, 2, 5} {
		rejectTechnology(t, zero, full, level, "", at)
	}
	for _, m := range []string{"tier1_core", "mana_stone"} {
		rejectTechnology(t, zero, full, 1, m, at)
	}
	for _, bad := range []time.Time{{}, time.Unix(0, 0), time.Unix(-1, 0)} {
		rejectTechnology(t, zero, full, 1, "", bad)
	}
	one, _, err := zero.Advance(full, 1, "", at)
	if err != nil {
		t.Fatal(err)
	}
	rejectTechnology(t, one, full, 1, "", at)
	rejectTechnology(t, one, full, 2, "tier1_core", at.Add(-time.Second))
	for _, m := range []string{"", "tier2_core", "tier3_core", "unknown"} {
		rejectTechnology(t, one, full, 2, m, at)
	}
	for _, bad := range []economy.Inventory{{0, 29, 15, 1}, {0, 30, 14, 1}, {0, 30, 15, 0, 1, 1, 1}, {-1, 30, 15, 1}} {
		rejectTechnology(t, one, bad, 2, "tier1_core", at)
	}
	rejectTechnology(t, one, economy.Inventory{0, 30, 15, 1}, 2, "mana_stone", at)
	two, _, err := one.Advance(full, 2, "tier1_core", at)
	if err != nil {
		t.Fatal(err)
	}
	for _, corrupt := range []func(*technology.State){
		func(s *technology.State) { s.Level-- },
		func(s *technology.State) { s.History[0].Level = 2 },
		func(s *technology.State) { s.History[1].Material = "tier2_core" },
		func(s *technology.State) { s.History[1].At = at.Add(-time.Second) },
		func(s *technology.State) { s.History[0].At = time.Time{} },
	} {
		bad := two.Clone()
		corrupt(&bad)
		if bad.Valid() || !two.Valid() {
			t.Fatal("validation or clone failed")
		}
		rejectTechnology(t, bad, full, 3, "tier2_core", at)
	}
}
