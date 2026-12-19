package instance_test

import (
	"encoding/json"
	"maps"
	"math"
	"testing"
	"time"

	"game/internal/economy"
	"game/internal/production"
)

func TestPhase5ALedgerTiming(t *testing.T) {
	r := production.Defaults()
	if !r.Valid() || r != (production.Rates{Food: 15, OriginOre: 3, CrystalOre: 2}) || (production.Rates{}).Valid() {
		t.Fatal(r)
	}
	var l production.Ledger
	if !l.Valid() {
		t.Fatal("empty ledger")
	}
	// 15 * (1/3 + 1/6) * 1.5 * .5 = 5.625
	for _, d := range []time.Duration{3, 6} {
		if err := l.Add(0, economy.Food, r.Food, time.Second, d*time.Second, 150, 50); err != nil {
			t.Fatal(err)
		}
	}
	got, err := l.Settle(nil)
	if err != nil || got[0] != 6 {
		t.Fatal(got, err)
	}
}

func TestPhase5ALedgerSwitches(t *testing.T) {
	var l production.Ledger
	for i := 0; i < 100; i++ {
		if err := l.Add(i%10, economy.Food, 15, 1, 100); err != nil {
			t.Fatal(err)
		}
	}
	// Each farm earned 1.5. Only five get an extra unit.
	for _, cell := range []int{20, 19} {
		if err := l.Add(cell, economy.OriginOre, 5, 1, 10); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Add(21, economy.CrystalOre, 3, 1, 2); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var saved production.Ledger
	if err = json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	reserves := map[int]int64{19: 0, 20: 10, 21: 1}
	want := map[int]int64{19: 0, 20: 0, 21: 1}
	for i := 0; i < 10; i++ {
		want[i] = 1
		if i < 5 {
			want[i]++
		}
	}
	for _, ledger := range []production.Ledger{l, saved, l.Clone()} {
		got, err := ledger.Settle(reserves)
		if err != nil || !maps.Equal(got, want) {
			t.Fatal(got, err)
		}
	}
	copy := l.Clone()
	copy.Discard(19)
	delete(copy.Cells(), 20)
	if copy.Cells()[19] != 0 || l.Cells()[19] != economy.OriginOre || copy.Cells()[20] != economy.OriginOre {
		t.Fatal("shared state")
	}
}

func TestPhase5ALedgerValidation(t *testing.T) {
	var l production.Ledger
	if err := l.Add(1, economy.OriginOre, math.MaxInt64, 1, 1); err != nil {
		t.Fatal(err)
	}
	for i, err := range []error{
		l.Add(1, economy.Food, 1, 1, 1),
		l.Add(1, economy.OriginOre, 1, 1, 2),
		l.Add(-1, economy.Food, 1, 1, 1),
		l.Add(0, economy.ManaStone, 1, 1, 1),
		l.Add(0, economy.Food, 1, 1, 0),
		l.Add(0, economy.Food, 1, -1, 1),
		l.Add(0, economy.Food, 1, 1, 1, -1),
		json.Unmarshal([]byte(`{"1":{"resource":2,"quantity":"-1/3"}}`), &l),
	} {
		if err == nil {
			t.Fatal(i)
		}
	}
	if _, err := l.Settle(nil); err == nil {
		t.Fatal("missing reserve")
	}
	if got, err := l.Settle(map[int]int64{1: math.MaxInt64}); err != nil || got[1] != math.MaxInt64 {
		t.Fatal(got, err)
	}
	if err := l.Add(2, economy.OriginOre, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Settle(map[int]int64{1: 1, 2: 1}); err == nil {
		t.Fatal("aggregate overflow")
	}
}

func TestPhase5ALedgerLargestRemainder(t *testing.T) {
	var l production.Ledger
	for cell, d := range []time.Duration{2, 8, 7} {
		if err := l.Add(cell, economy.OriginOre, 1, d, 10); err != nil {
			t.Fatal(err)
		}
	}
	got, err := l.Settle(map[int]int64{0: 2, 1: 2, 2: 2})
	if err != nil || !maps.Equal(got, map[int]int64{0: 0, 1: 1, 2: 1}) {
		t.Fatal(got, err)
	}
}
