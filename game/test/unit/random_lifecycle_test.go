package instance_test

import (
	"encoding/json"
	"testing"

	"game/internal/event"
)

func TestLifecycleAudience(t *testing.T) {
	var c event.LifecycleCheckpoint
	private := event.PendingEvent{DefinitionID: "test", ID: 1, Visibility: event.Private, Recipient: "owner"}
	if !c.Add(private) || c.Add(event.PendingEvent{DefinitionID: "test", ID: 1, Visibility: event.Global}) {
		t.Fatal("expected only the first registration to succeed")
	}
	for _, viewer := range []string{"", "other"} {
		if _, ok := c.Project(1, viewer); ok {
			t.Fatalf("private event leaked to %q", viewer)
		}
	}
	notice, ok := c.Project(1, "owner")
	data, err := json.Marshal(notice)
	if !ok || err != nil || string(data) != `{"id":1}` {
		t.Fatalf("unexpected projection %s: %v", data, err)
	}
	if !c.Add(event.PendingEvent{DefinitionID: "test", ID: 2, Visibility: event.Global}) {
		t.Fatal("global registration failed")
	}
	if n, ok := c.Project(2, "other"); !ok || n.ID != 2 {
		t.Fatal("global event missing")
	}
	for _, invalid := range []event.PendingEvent{
		{DefinitionID: "test", ID: 3, Visibility: event.Private},
		{DefinitionID: "test", ID: 3, Visibility: event.Global, Recipient: "owner"},
		{DefinitionID: "test", ID: 3, Visibility: event.Global, Due: -1},
		{Visibility: event.Global},
	} {
		if c.Add(invalid) {
			t.Fatalf("accepted invalid event %+v", invalid)
		}
	}
}
func TestInvalidEventCheckpoint(t *testing.T) {
	for _, c := range []event.LifecycleCheckpoint{
		{Pending: map[uint64]event.PendingEvent{1: {ID: 2, DefinitionID: "test", Visibility: event.Global}}},
		{Resolved: map[uint64]bool{1: true}, Claimed: map[uint64]bool{1: true}},
	} {
		if c.Valid() {
			t.Fatal("inconsistent checkpoint accepted")
		}
	}
}
