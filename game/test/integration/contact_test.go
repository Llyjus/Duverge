package instance_test

import (
	"game/internal/tile"
	"testing"
	"testing/synctest"
)

func TestFirstContactAndTeamIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		if !i.IsTeammate("a", "b") || i.IsTeammate("a", "c") || i.HasContact("a", "b") {
			t.Fatal("team and contact conflated")
		}
		c, _ := i.BasePosition("c")
		productionOK(t, i.DiscoverTile("a", c))
		if i.HasContact("c", "a") {
			t.Fatal("discovery triggered contact")
		}
		scoutBase6C(t, i, "a", "c")
		first, ok := i.FirstContact("c", "a")
		if !ok || first.Discoverer != "a" || first.Other != "c" || first.Cause != "base" || first.Position != c {
			t.Fatal(first)
		}
		productionOK(t, i.EstablishContact("a", "b", c))
		if !i.HasContact("b", "a") || i.HasContact("b", "c") {
			t.Fatal("transitive contact")
		}
		if i.EstablishContact("b", "d", tile.Position{X: -1}) == nil || i.EstablishContact("b", "ghost", c) == nil {
			t.Fatal("invalid contact")
		}
		productionOK(t, i.EstablishContact("c", "a", c))
		if got, _ := i.FirstContact("a", "c"); got != first {
			t.Fatal("overwritten first contact")
		}
	})
}
