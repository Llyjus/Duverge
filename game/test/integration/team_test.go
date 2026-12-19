package instance_test

import (
	"context"
	"game/internal/instance"
	"testing"
	"testing/synctest"
)

func match6D(t *testing.T, mode string) *instance.GameInstance {
	m := instance.NewTimedManager(0, func(context.Context, string) error { return nil })
	deferCleanup := func() { m.StopAll(context.Background()) }
	t.Cleanup(deferCleanup)
	i, e := m.CreateMatch("match", "r", mode, []string{"a", "b", "c", "d"})
	productionOK(t, e)
	if _, e = i.Join("g", "r", "unknown"); e == nil {
		t.Fatal("unlisted player")
	}
	for _, u := range []string{"d", "a", "c", "b"} {
		_, e = i.Join("g", "r", u)
		productionOK(t, e)
		seedRoles(t, i, u)
	}
	return i
}
func TestDuoContact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		check := func(u string, want bool) {
			v, _ := i.View(u, u)
			if v.Fields["map_shared"] != want {
				t.Fatal(u, v.Fields["map_shared"])
			}
			mv, _ := i.MapView(u)
			found := false
			for _, x := range mv.Tiles {
				found = found || x.Shared
			}
			if !want && found || u == "b" && want && !found {
				t.Fatal(u, found)
			}
		}
		a, _ := i.BasePosition("a")
		b, _ := i.BasePosition("b")
		productionOK(t, i.DiscoverTile("a", b))
		check("a", false)
		check("b", false)
		scoutBase6C(t, i, "a", "b")
		check("a", true)
		check("b", true)
		check("d", false)
		if i.CanUseTile("b", a) || attack6C(i, "a", "b", 1) == nil {
			t.Fatal("shared access or friendly fire")
		}
		v, _ := i.View("b", "a")
		if _, ok := v.Fields["base_hp"]; ok {
			t.Fatal("private hp")
		}
	})
}
