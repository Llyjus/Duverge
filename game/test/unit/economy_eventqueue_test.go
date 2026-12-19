package instance_test

import (
	"testing"
	"time"

	eq "game/internal/eventqueue"
)

func TestEconomyQueueOrdering(t *testing.T) {
	var q eq.Queue
	now := time.Unix(100, 0)
	add := func(id, a, b string) bool {
		return q.Enqueue(eq.Event{ID: id, Owner: a, Kind: eq.Directed, Participants: []string{a, b}})
	}
	if !add("1", "a", "b") || add("2", "a", "b") || !add("2", "b", "a") || !add("3", "b", "c") || !add("4", "c", "d") || !add("5", "e", "f") {
		t.Fatal(q)
	}
	q.Advance(now)
	for i, e := range q.Events {
		if (i == 0 || i == 4) != e.StartedAt.Equal(now) {
			t.Fatal(e)
		}
	}
	if !q.Remove("1") || q.Remove("1") {
		t.Fatal(q)
	}
	q.Advance(now)
	if x := q.Advance(now.Add(12 * time.Second)); len(x) != 2 || x[0].ID != "2" || x[1].ID != "5" {
		t.Fatal(x)
	}
	if e, _ := q.Find("3"); !e.Deadline.Equal(now.Add(22 * time.Second)) {
		t.Fatal(e)
	}
}

func TestEconomyQueueValidation(t *testing.T) {
	var q eq.Queue
	now := time.Unix(100, 0)
	for _, p := range [][]string{{"a"}, {"b", "c"}, {"a", "a"}, {"a", ""}, {"a", "b", "c"}} {
		if q.Enqueue(eq.Event{ID: "x", Owner: "a", Kind: eq.Directed, Participants: p}) {
			t.Fatal(p)
		}
	}
	e := eq.Event{ID: "x", Owner: "a", Kind: eq.Directed, Participants: []string{"a", "b"}}
	if !q.Enqueue(e) {
		t.Fatal(e)
	}
	e.Participants[1] = "c"
	q.Advance(now)
	c := q.Clone()
	c.Events[0].Participants[1] = "a"
	if c.Valid() || !q.Valid() || q.Events[0].Participants[1] != "b" {
		t.Fatal(c, q)
	}
	c = q.Clone()
	c.Events[0].Deadline = now
	if c.Valid() {
		t.Fatal(c)
	}
	e.ID = "y"
	e.StartedAt = now
	e.Deadline = now.Add(10 * time.Second)
	q.Events = append(q.Events, e)
	if q.Valid() {
		t.Fatal(q)
	}
}
