package instance_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"game/internal/consumption"
)

func TestPhase5BConsumptionSegments(t *testing.T) {
	var l consumption.Ledger
	check := func(l consumption.Ledger, want int64) {
		t.Helper()
		if got, err := l.Amount(); !l.Valid() || err != nil || got != want {
			t.Fatal(got, err, want)
		}
	}
	check(l, 0)
	if data, err := json.Marshal(l); err != nil || json.Unmarshal(data, &l) != nil {
		t.Fatal(string(data), err)
	}
	check(l, 0)
	// Two people weighted 100 and 50, then three ordinary people at a new interval.
	// 10*1.5*1/3*1.5*0.5 = 3.75. The next 3.75 brings the exact total to 7.5.
	if err := l.Add(10, 150, time.Second, 3*time.Second, 150, 50); err != nil {
		t.Fatal(err)
	}
	check(l, 4)
	snapshot := l
	data, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `"15/4"` {
		t.Fatal(string(data))
	}
	var saved consumption.Ledger
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	for _, ledger := range []*consumption.Ledger{&l, &saved} {
		if err := ledger.Add(10, 300, time.Second, 8*time.Second); err != nil {
			t.Fatal(err)
		}
		check(*ledger, 8)
	}
	check(snapshot, 4)
	// Many sub-unit segments must not round separately.
	var tiny consumption.Ledger
	for i := 0; i < 100; i++ {
		if err := tiny.Add(10, 300, 1, 100); err != nil {
			t.Fatal(err)
		}
	}
	check(tiny, 30)
	for _, err := range []error{tiny.Add(0, 300, 1, 1), tiny.Add(10, 0, 1, 1), tiny.Add(10, 300, 0, 1), tiny.Add(10, 300, 1, 1, 0)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	check(tiny, 30)
}

func TestPhase5BConsumptionValidation(t *testing.T) {
	var l consumption.Ledger
	if err := l.Add(math.MaxInt64, 100, math.MaxInt64, math.MaxInt64); err != nil {
		t.Fatal(err)
	}
	for i, err := range []error{
		l.Add(1, 100, 1, 2), l.Add(-1, 100, 1, 1), l.Add(1, -1, 1, 1), l.Add(1, 100, -1, 1), l.Add(1, 100, 1, 0), l.Add(1, 100, 1, 1, -1),
	} {
		if err == nil {
			t.Fatal(i)
		}
	}
	for _, data := range []string{`null`, `"-1/3"`, `"1/0"`, `"9223372036854775808"`, `{}`} {
		if json.Unmarshal([]byte(data), &l) == nil {
			t.Fatal(data)
		}
	}
	if got, err := l.Amount(); got != math.MaxInt64 || err != nil {
		t.Fatal(got, err)
	}
}

func TestPhase5BFoodBalances(t *testing.T) {
	for _, tc := range []struct{ stock, debt, change, remaining, owed int64 }{
		{8, 0, 5, 3, 0}, {8, 0, 8, 0, 0}, {8, 0, 11, 0, 3}, {0, 3, 5, 0, 8}, {0, 3, 0, 0, 3}, {0, 1, math.MaxInt64 - 1, 0, math.MaxInt64},
	} {
		s, d, err := consumption.Settle(tc.stock, tc.debt, tc.change)
		if err != nil || s != tc.remaining || d != tc.owed {
			t.Fatal(tc, s, d, err)
		}
		s, d, err = consumption.Credit(tc.debt, tc.stock, tc.change)
		if err != nil || s != tc.owed || d != tc.remaining {
			t.Fatal(tc, s, d, err)
		}
	}
	for _, v := range [][3]int64{{-1, 0, 1}, {0, -1, 1}, {0, 0, -1}, {1, 1, 1}, {0, math.MaxInt64, 1}} {
		if _, _, err := consumption.Settle(v[0], v[1], v[2]); err == nil {
			t.Fatal(v)
		}
		if _, _, err := consumption.Credit(v[1], v[0], v[2]); err == nil {
			t.Fatal(v)
		}
	}
}
