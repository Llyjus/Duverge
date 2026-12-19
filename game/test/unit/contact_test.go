package instance_test

import (
	"testing"
	"time"

	"game/internal/diplomacy"
	"game/internal/tile"
)

func TestContactFirstDiscovery(t *testing.T) {
	first := diplomacy.Record{Discoverer: "a:b", Other: "c", Cause: "base", At: time.Unix(2, 0), Position: tile.Position{X: 1}}
	c := make(diplomacy.Contacts, 1, 6)
	c[0] = first
	second := diplomacy.Record{Discoverer: "a", Other: "b:c", Cause: "production", At: time.Unix(1, 0)}
	next, err := c.Add(second)
	if err != nil || !next.Valid() || len(next) != 2 || c[:2][1] != (diplomacy.Record{}) {
		t.Fatalf("append changed snapshot or failed: %v %v", next, err)
	}
	if got, ok := next.Find("c", "a:b"); !ok || got != first {
		t.Fatalf("reverse lookup: %v %v", got, ok)
	}
	if got, ok := next.Find("a", "b:c"); !ok || got != second {
		t.Fatal("colon IDs collided")
	}
	for _, pair := range [][2]string{{"c", "a:b"}, {"a:b", "c"}} {
		repeated := diplomacy.Record{Discoverer: pair[0], Other: pair[1], Cause: "ability", At: time.Unix(3, 0)}
		same, err := next.Add(repeated)
		if err != nil || len(same) != 2 || &same[0] != &next[0] || same[0] != first {
			t.Fatal("repeated discovery changed history")
		}
		if (diplomacy.Contacts{first, repeated}).Valid() {
			t.Fatal("accepted duplicate")
		}
	}
}

func TestContactValidation(t *testing.T) {
	good := diplomacy.Record{Discoverer: "a", Other: "b", Cause: "contest", At: time.Unix(1, 0)}
	for _, change := range []func(*diplomacy.Record){
		func(r *diplomacy.Record) { r.Discoverer = "" },
		func(r *diplomacy.Record) { r.Other = " " },
		func(r *diplomacy.Record) { r.Other = "a" },
		func(r *diplomacy.Record) { r.Cause = "unknown" },
		func(r *diplomacy.Record) { r.Position.X = -1 },
		func(r *diplomacy.Record) { r.Position.Y = -1 },
		func(r *diplomacy.Record) { r.At = time.Unix(0, 0) },
		func(r *diplomacy.Record) { r.At = time.Time{} },
		func(r *diplomacy.Record) { r.Cause = "legacy" },
		func(r *diplomacy.Record) { r.Cause = "legacy"; r.At = time.Time{}; r.Position.X = 1 },
	} {
		r := good
		change(&r)
		if _, err := (diplomacy.Contacts{}).Add(r); err == nil || (diplomacy.Contacts{r}).Valid() {
			t.Errorf("accepted %+v", r)
		}
	}
	var c diplomacy.Contacts
	for i, pair := range []string{"ab", "ac", "ad", "bc", "bd", "cd", "ae"} {
		r := good
		r.Discoverer, r.Other = pair[:1], pair[1:]
		if i == 0 {
			r.Cause = "legacy"
			r.At = time.Time{}
		}
		if i == 1 {
			r.Cause = "ability"
		}
		next, err := c.Add(r)
		if i == 6 {
			if err == nil || append(c, r).Valid() {
				t.Fatal("accepted seventh pair")
			}
			if same, err := c.Add(c[0]); err != nil || len(same) != 6 {
				t.Fatal("duplicate at capacity failed")
			}
			break
		}
		if err != nil || !next.Valid() {
			t.Fatalf("pair %s: %v", pair, err)
		}
		c = next
	}
}
