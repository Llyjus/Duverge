package instance_test

import (
	"encoding/json"
	"testing"
	"time"

	"game/internal/event"
)

func TestEventLifecycleCheckpointReplay(t *testing.T) {
	c := event.LifecycleCheckpoint{NextDraw: 42, CooldownUntil: map[string]time.Duration{"owner": time.Minute}}
	for _, id := range []uint64{1, 2, 3} {
		if !c.Add(event.PendingEvent{DefinitionID: "internal", ID: id, Due: time.Second, Visibility: event.Private, Recipient: "owner"}) {
			t.Fatalf("registration failed for %d", id)
		}
	}
	if !c.Finish(1, false) || !c.Finish(2, true) || c.Finish(4, true) {
		t.Fatal("unexpected terminal transition")
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var restored event.LifecycleCheckpoint
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if !restored.Valid() || restored.NextDraw != 42 || !restored.Resolved[1] || !restored.Claimed[2] || restored.CooldownUntil["owner"] != time.Minute ||
		len(restored.Pending) != 1 || restored.Pending[3].DefinitionID != "internal" || restored.Pending[3].Due != time.Second {
		t.Fatalf("incomplete restore %+v", restored)
	}
	for _, id := range []uint64{1, 2} {
		if restored.Add(event.PendingEvent{DefinitionID: "test", ID: id, Visibility: event.Global}) || restored.Finish(id, true) || restored.Finish(id, false) {
			t.Fatalf("replayed terminal event %d", id)
		}
	}
	if _, ok := restored.Project(3, "owner"); !ok || !restored.Finish(3, true) || restored.Finish(3, true) {
		t.Fatal("pending event should be claimable exactly once")
	}
}
