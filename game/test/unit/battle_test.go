package instance_test

import (
	"game/internal/battle"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestBattleSelection(t *testing.T) {
	for _, kind := range []string{"contest", "siege"} {
		m, err := battle.New("42", kind, "a:x", "b", time.Unix(42, 0))
		if err != nil || !m.Valid() || m.Index("a:x") != 0 || m.Index("b") != 1 || m.Index("other") != -1 || m.Ready() {
			t.Fatal(m, err)
		}
		apply := func(user, action string, ids []string) {
			t.Helper()
			next, e := m.Apply(user, action, ids)
			if e != nil || !next.Valid() {
				t.Fatal(action, next, e)
			}
			m = next
		}
		input := []string{"a:x:1", "a:x:2"}
		apply("a:x", "deploy", input)
		input[0] = "changed"
		prev := m
		apply("b", "deploy", []string{"b:3"})
		m.Sides[0].IDs[0] = "a:x:7"
		if prev.Sides[0].IDs[0] != "a:x:1" {
			t.Fatal("shared selection")
		}
		apply("a:x", "deploy", []string{})
		if len(m.Sides[0].IDs) != 0 || m.Sides[0].Confirmed {
			t.Fatal(m)
		}
		apply("a:x", "deploy", []string{"a:x:9"})
		apply("a:x", "confirm", nil)
		if m.Ready() || !slices.Equal(m.Sides[0].IDs, []string{"a:x:9"}) {
			t.Fatal(m)
		}
		for _, action := range []string{"confirm", "abandon", "deploy"} {
			var ids []string
			if action == "deploy" {
				ids = []string{"a:x:4"}
			}
			if next, e := m.Apply("a:x", action, ids); e == nil || !reflect.DeepEqual(next, m) {
				t.Fatal(action, next, e)
			}
		}
		apply("a:x", "famine", nil)
		if !m.Sides[0].Confirmed || len(m.Sides[0].IDs) != 0 {
			t.Fatal(m)
		}
		apply("b", "famine", nil)
		if m.Ready() || len(m.Sides[1].IDs) != 0 {
			t.Fatal(m)
		}
		apply("b", "deploy", []string{"b:3"})
		apply("b", "abandon", nil)
		if !m.Ready() || len(m.Sides[1].IDs) != 0 {
			t.Fatal(m)
		}
	}
}

func TestBattleInvalid(t *testing.T) {
	due := time.Unix(42, 0)
	m, _ := battle.New("42", "siege", "a", "b", due)
	for _, args := range []struct {
		id, kind, a, b string
		due            time.Time
	}{
		{"", "siege", "a", "b", due}, {"42", "other", "a", "b", due}, {"42", "contest", "a", "a", due}, {"42", "contest", "", "b", due}, {"42", "contest", "a", "b", time.Time{}},
	} {
		if _, e := battle.New(args.id, args.kind, args.a, args.b, args.due); e == nil {
			t.Fatal(args)
		}
	}
	for _, ids := range [][]string{{"a:0"}, {"a:01"}, {"b:1"}, {"a:1", "a:1"}, {"a:1:2"}, {"a:18446744073709551616"}, {"1"}} {
		bad := m
		bad.Sides[0].IDs = ids
		if _, e := m.Apply("a", "deploy", ids); e == nil || bad.Valid() {
			t.Fatal(ids)
		}
	}
	for _, args := range []struct {
		user, action string
		ids          []string
	}{{"c", "confirm", nil}, {"a", "other", nil}, {"a", "confirm", []string{"a:1"}}} {
		if _, e := m.Apply(args.user, args.action, args.ids); e == nil {
			t.Fatal(args)
		}
	}
}

func TestBattleParse(t *testing.T) {
	parse := func(kind, data string, want []string) {
		t.Helper()
		id, ids, e := battle.ParseAction(kind, "a:x", []byte(data))
		if e != nil || id != "42" || !reflect.DeepEqual(ids, want) {
			t.Fatal(id, ids, e)
		}
	}
	const plain = `{"battle_id":"42"}`
	parse("deployBattle", `{"character_ids":["1","2"],"battle_id":"42"}`, []string{"a:x:1", "a:x:2"})
	parse("deployBattle", `{"battle_id":"42","character_ids":[]}`, []string{})
	parse("confirmBattle", plain, nil)
	parse("abandonBattle", plain, nil)
	reject := func(kind, data string) {
		t.Helper()
		if _, _, e := battle.ParseAction(kind, "a", []byte(data)); e == nil {
			t.Fatal(kind, data)
		}
	}
	reject("famine", plain)
	reject("deployBattle", plain)
	for _, raw := range []string{`null`, `[1]`, `["01"]`, `["a:1"]`, `["1","1"]`, `["0"]`, `[null]`, `[],"character_ids":[]`} {
		reject("deployBattle", `{"battle_id":"42","character_ids":`+raw+`}`)
	}
	for _, raw := range []string{`{}`, plain + plain, `{"battle_id":42}`, `{"battle_id":""}`, `{"battle_id":"42","battle_id":"43"}`, `{"battle_id":"42","character_ids":[]}`, `{"battle_id":"42","extra":0}`, `{"Battle_ID":"42"}`} {
		reject("confirmBattle", raw)
		reject("abandonBattle", raw)
	}
}
