package instance_test

import (
	"game/internal/event"
	"testing"
	"time"
)

type discoveryStub struct{ item event.HiddenResource }

func (s discoveryStub) Discover(event.Context) (event.HiddenResource, bool) { return s.item, true }
func TestDiscoveryIsOptIn(t *testing.T) {
	c := event.Context{Trigger: event.Exploration, User: "u", At: time.Unix(1, 0)}
	if _, ok := event.PreviewDiscovery(nil, c); ok {
		t.Fatal("unconfigured drop")
	}
	for _, bad := range []event.HiddenResource{{Kind: event.HiddenCatalyst}, {Kind: "food", ID: "item"}} {
		if _, ok := event.PreviewDiscovery(discoveryStub{bad}, c); ok {
			t.Fatal(bad)
		}
	}
	c.Trigger = event.Production
	if _, ok := event.PreviewDiscovery(discoveryStub{event.HiddenResource{Kind: event.HiddenCatalyst, ID: "item"}}, c); ok {
		t.Fatal("non-scouting source")
	}
}
