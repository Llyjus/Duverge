package instance_test

import (
	"game/internal/event"
	"testing"
	"testing/synctest"
)

type discoveryProbe struct{ calls []event.Context }

func (p *discoveryProbe) Discover(c event.Context) (event.HiddenResource, bool) {
	p.calls = append(p.calls, c)
	return event.HiddenResource{Kind: event.HiddenCatalyst, ID: "test-item"}, true
}
func TestDiscoveryOnlyFromPersonalScouting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		p := new(discoveryProbe)
		pos, _ := i.BasePosition("c")
		productionOK(t, i.DiscoverTile("a", pos))
		if _, ok := i.PreviewDiscovery("a", pos, p); ok {
			t.Fatal("discovery alone")
		}
		scoutBase6C(t, i, "a", "c")
		productionOK(t, i.EstablishContact("a", "b", pos))
		if _, ok := i.PreviewDiscovery("b", pos, p); ok {
			t.Fatal("shared vision")
		}
		if _, ok := i.PreviewDiscovery("a", pos, nil); ok {
			t.Fatal("unconfigured drop")
		}
		got, ok := i.PreviewDiscovery("a", pos, p)
		if !ok || got.Kind != event.HiddenCatalyst || len(p.calls) != 1 || p.calls[0].Position != pos || p.calls[0].User != "a" {
			t.Fatal(got, p.calls)
		}
		tech, _ := i.Technology("a")
		if len(tech.Catalysts) != 0 {
			t.Fatal("preview granted a catalyst")
		}
	})
}
