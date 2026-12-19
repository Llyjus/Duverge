package instance_test

import (
	"encoding/json"
	"testing"
	"time"

	eq "game/internal/eventqueue"
)

func TestEconomyAuctionQueueRestore(t *testing.T) {
	var q eq.Queue
	at := func(s int64) time.Time { return time.Unix(100+s, 0).UTC() }
	auction := func(id, owner string) bool {
		return q.Enqueue(eq.Event{ID: id, Kind: eq.Auction, Owner: owner, Participants: []string{"a", "b", "c", "d"}})
	}
	q.Enqueue(eq.Event{ID: "ab", Owner: "a", Kind: eq.Directed, Participants: []string{"a", "b"}})
	q.Advance(at(0))
	q.Enqueue(eq.Event{ID: "bc", Owner: "b", Kind: eq.Directed, Participants: []string{"b", "c"}})
	if !auction("first", "a") || auction("dup", "a") || !auction("second", "b") {
		t.Fatal(q)
	}
	q.Advance(at(1))
	if q.ResetAuction("first", at(2)) || !q.Events[1].StartedAt.IsZero() {
		t.Fatal(q)
	}
	if x := q.Advance(at(10)); len(x) != 1 || x[0].ID != "ab" {
		t.Fatal(x)
	}
	if !q.ResetAuction("first", at(14)) || q.ResetAuction("first", at(13)) || q.ResetAuction("first", at(19)) {
		t.Fatal(q)
	}
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	var restored eq.Queue
	if err = json.Unmarshal(data, &restored); err != nil || !restored.Valid() {
		t.Fatal(err, restored)
	}
	if x := restored.DropParticipant("d"); len(x) != 0 || len(restored.Events[1].Participants) != 3 {
		t.Fatal(x)
	}
	if x := restored.Advance(at(18)); len(x) != 0 {
		t.Fatal(x)
	}
	if x := restored.Advance(at(19)); len(x) != 1 || x[0].ID != "first" {
		t.Fatal(x)
	}
	if e, _ := restored.Find("second"); !e.Deadline.Equal(at(24)) {
		t.Fatal(e)
	}
	if x := restored.DropParticipant("b"); len(x) != 2 || len(restored.Events) != 0 {
		t.Fatal(x)
	}
}
