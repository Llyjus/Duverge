package instance_test

import (
	"encoding/json"
	"fmt"
	"game/internal/exploration"
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/world"
	"math"
	"reflect"
	"testing"
	"time"
)

func scoutBoard(t *testing.T) (*world.Map, *fog.Fog) {
	t.Helper()
	c := world.DefaultConfig()
	b := &world.Map{Config: c, Tiles: make([]tile.Tile, c.Width*c.Height)}
	for i := range b.Tiles {
		b.Tiles[i].Terrain = tile.Plains
	}
	b.Bases[0] = tile.Position{X: 5, Y: 7}
	b.Tiles[7*c.Width+5].Building = tile.Base
	f, err := fog.New(b, "alice", b.Bases[0])
	if err != nil {
		t.Fatal(err)
	}
	return b, f
}

func TestPhase4CRate(t *testing.T) {
	s := exploration.New(0)
	if s.Duration(-1) != 0 || s.Duration(0) != 0 || s.Duration(1) != 10*time.Second || s.Duration(2) != 6666666666 || s.Duration(math.MaxInt) != 1 {
		t.Fatal("worker scaling")
	}
	for source, n := range map[string]int{"": 20, "zero": 0, "negative": -1, " ": 1} {
		if s.SetMultiplier(source, n) == nil || len(s.Multipliers) != 0 {
			t.Fatal(source)
		}
	}
	if s.SetMultiplier(exploration.FamineSource, 50) != nil || s.Duration(1) != 20*time.Second {
		t.Fatal("famine")
	}
	if s.SetMultiplier("buff", 150) != nil || s.Efficiency() != 0.75 || s.Duration(2) != 8888888888 {
		t.Fatal("precision")
	}
	c := s.Clone()
	c.SetMultiplier("buff", 200)
	if c.Duration(1) != 10*time.Second || s.Duration(1) != 13333333333 {
		t.Fatal("replace or clone")
	}
	s.RemoveMultiplier("buff")
	s.RemoveMultiplier("buff")
	if s.Duration(1) != 20*time.Second {
		t.Fatal("lost famine")
	}
	s.RemoveMultiplier(exploration.FamineSource)
	if s.Duration(1) != 10*time.Second {
		t.Fatal("revoke")
	}
	for i := 0; i < 10; i++ {
		s.SetMultiplier(fmt.Sprint(i), 1)
	}
	if s.Duration(1) != math.MaxInt64 {
		t.Fatal("overflow")
	}
}

func TestPhase4CStrictAction(t *testing.T) {
	b, f := scoutBoard(t)
	s := exploration.New(42)
	if s.Apply(b, f, []byte(`{"mode":"directional","x":2,"y":0}`)) != nil {
		t.Fatal("directional")
	}
	before := s.Clone()
	for _, raw := range []string{
		fmt.Sprintf("%257s", `{"mode":"random"}`), "", "null", "[]", "{}",
		`{"mode":"bogus"}`,
		`{"mode":"random","x":0}`,
		`{"mode":"random"}{}`,
		`{"mode":"random","mode":"random"}`,
		`{"Mode":"random"}`,
		`{"mode":"manual","x":1}`,
		`{"mode":"manual","x":1,"x":1,"y":0}`,
		`{"mode":"manual","x":1,"y":null}`,
		`{"mode":"manual","x":"1","y":0}`,
		`{"mode":"manual","x":1.0,"y":0}`,
		`{"mode":"manual","x":1,"y":1}`,
		`{"mode":"manual","x":0,"y":0}`,
		`{"mode":"manual","x":9223372036854775807,"y":0}`,
		`{"mode":"directional","x":9223372036854775808,"y":0}`,
		`{"mode":"directional","x":1,"y":0,"extra":false}`,
	} {
		if s.Apply(b, f, []byte(raw)) == nil || !reflect.DeepEqual(before, s) {
			t.Fatal(raw)
		}
	}
	data, err := json.Marshal(s.View(f))
	if err != nil || string(data) != `{"mode":"directional","target":{"x":1,"y":0},"destination":{"x":2,"y":0}}` {
		t.Fatal(string(data), err)
	}
	before.Target.X++
	before.Destination.Y++
	if s.Target.X != 6 || s.Destination.Y != 0 {
		t.Fatal("shared pointers")
	}
}

func TestPhase4CCandidates(t *testing.T) {
	b, f := scoutBoard(t)
	east := tile.Position{X: 6, Y: 7}
	if f.Discover(b, east) != nil {
		t.Fatal("discover")
	}
	counts := map[tile.Position]int{}
	ties := map[tile.Position]int{}
	for seed := range 4096 {
		s := exploration.New(uint64(seed))
		if !s.Ensure(b, f) {
			t.Fatal("empty")
		}
		counts[*s.Target]++
		rng := s.RNG
		if !s.Ensure(b, f) || rng != s.RNG {
			t.Fatal("reselected")
		}
		raw := fmt.Sprintf(`{"mode":"directional","x":%d,"y":%d}`, math.MaxInt, math.MinInt)
		if s.Apply(b, f, []byte(raw)) != nil {
			t.Fatal("extreme endpoint")
		}
		ties[*s.Target]++
	}
	for _, p := range f.Frontier(b) {
		if counts[p] < 850 || counts[p] > 1200 {
			t.Fatal(counts)
		}
	}
	if len(ties) != 2 || ties[east] == 0 || ties[tile.Position{X: 5, Y: 6}] == 0 {
		t.Fatal(ties)
	}
	s := exploration.New(42)
	if s.Apply(b, f, []byte(`{"mode":"manual","x":1,"y":0}`)) != nil || s.RNG != 42 {
		t.Fatal("manual")
	}
	p, err := s.Complete(b, f)
	if err != nil || p != east || s.Mode != exploration.Random || f.Knowledge(east) != fog.Scouted || !f.CanScout(b, *s.Target) {
		t.Fatal(s, err)
	}
}

func TestPhase4CReselect(t *testing.T) {
	b, f := scoutBoard(t)
	s := exploration.New(33)
	if s.Validate(b, f) == nil {
		t.Fatal("missing target")
	}
	if s.Apply(b, f, []byte(`{"mode":"directional","x":3,"y":0}`)) != nil {
		t.Fatal("apply")
	}
	if f.Scout(b, *s.Target) != nil || s.Validate(b, f) == nil {
		t.Fatal("stale")
	}
	if !s.Ensure(b, f) || s.View(f).Target.X != 2 || s.Destination.X != 3 {
		t.Fatal("reselect")
	}
	for range 2 {
		if _, err := s.Complete(b, f); err != nil {
			t.Fatal(err)
		}
	}
	if s.Mode != exploration.Random || s.Destination != nil || s.Validate(b, f) != nil {
		t.Fatal("arrival")
	}
	for _, edit := range []func(*exploration.State){
		func(c *exploration.State) { c.Mode = "invalid" },
		func(c *exploration.State) { c.Mode = exploration.Directional },
		func(c *exploration.State) { c.Destination = &tile.Position{} },
		func(c *exploration.State) { c.Multipliers = map[string]int{"buff": 0} },
	} {
		c := s.Clone()
		edit(&c)
		if c.Validate(b, f) == nil {
			t.Fatal(c)
		}
	}
}
