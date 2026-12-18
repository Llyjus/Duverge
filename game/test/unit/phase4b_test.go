package instance_test

import (
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/world"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

func fogBoard(t *testing.T) (*world.Map, *fog.Fog) {
	t.Helper()
	c := world.DefaultConfig()
	b := &world.Map{Config: c, Tiles: make([]tile.Tile, c.Width*c.Height)}
	for i := range b.Tiles {
		b.Tiles[i].Terrain = tile.Plains
	}
	b.Bases[0] = tile.Position{X: 1, Y: 3}
	b.Tiles[64].Building = tile.Base
	b.Tiles[63].InfiniteCrop = true
	b.Tiles[65].Terrain = tile.Water
	f, err := fog.New(b, "alice", b.Bases[0])
	if err != nil {
		t.Fatal(err)
	}
	return b, f
}

func TestPhase4BFrontier(t *testing.T) {
	b, f := fogBoard(t)
	water, bank, far := tile.Position{X: 2, Y: 3}, tile.Position{X: 3, Y: 3}, tile.Position{X: 4, Y: 3}
	if f.CanScout(b, tile.Position{X: 2, Y: 2}) || f.Scout(b, water) != nil || !f.CanUse(b, water) || f.CanScout(b, bank) {
		t.Fatal("diagonal or water traversal")
	}
	if f.Discover(b, bank) != nil || f.CanUse(b, bank) || f.Scout(b, bank) == nil || f.CanScout(b, far) {
		t.Fatal("discovery bypassed scouting")
	}
	b.Permissions.GrantRiverCrossing("alice", "bridge")
	if !slices.Contains(f.Frontier(b), bank) || f.Scout(b, bank) != nil {
		t.Fatal("bridge")
	}
	b.Permissions.RevokeRiverCrossing("alice", "bridge")
	if !f.CanScout(b, far) || !f.CanUse(b, bank) || f.CanScout(b, tile.Position{X: 2, Y: 2}) {
		t.Fatal("revocation")
	}
	if f.Hide(b, water) != nil || !f.CanScout(b, far) {
		t.Fatal("isolated bank")
	}
	ps := f.Frontier(b)
	if q, ok := f.DirectedCandidate(b, far); !ok || q != far {
		t.Fatal(q)
	}
	if q, ok := f.RandomCandidate(b, rand.New(rand.NewSource(42))); !ok || !slices.Contains(ps, q) {
		t.Fatal(q)
	}
	for i := range b.Tiles {
		p := tile.Position{X: i % b.Config.Width, Y: i / b.Config.Width}
		if f.CanScout(b, p) != slices.Contains(ps, p) {
			t.Fatal("frontier mismatch", p)
		}
	}
}

func TestPhase4BHistoryAndBoundaries(t *testing.T) {
	b, f := fogBoard(t)
	p := tile.Position{X: 1, Y: 4}
	b.Tiles[85].Mine.OriginOre = 85
	if f.Discover(b, p) != nil {
		t.Fatal("discovery")
	}
	b.Tiles[85].Mine.OriginOre = 42
	if f.Discover(b, p) != nil || f.Tiles(b)[2].OriginOre != 85 || f.CanUse(b, p) {
		t.Fatal("stale information refreshed")
	}
	clone := f.Clone()
	if f.Scout(b, p) != nil || !f.CanUse(b, p) || f.Tiles(b)[2].OriginOre != 42 || len(f.Snapshot().History) != 0 || clone.Knowledge(p) != fog.Discovered {
		t.Fatal("scout or clone")
	}
	for _, q := range []tile.Position{{X: math.MaxInt}, {Y: math.MinInt}, {X: b.Config.Width}, {Y: b.Config.Height}} {
		if _, ok := f.Absolute(q); ok {
			t.Fatal(q)
		}
		if _, ok := f.Relative(q); ok {
			t.Fatal(q)
		}
		if f.HideRegion(b, []tile.Position{p, q}) == nil || !f.CanUse(b, p) {
			t.Fatal("partial hide")
		}
	}
	if clone.HideRegion(b, []tile.Position{p, b.Bases[0], {X: 0, Y: 3}, p}) != nil || len(clone.Tiles(b)) != 1 || clone.Knowledge(b.Bases[0]) != fog.Scouted || len(clone.Snapshot().History) != 0 {
		t.Fatal("region hide")
	}
	if clone.Discover(b, p) != nil || clone.Tiles(b)[1].OriginOre != 42 {
		t.Fatal("old history survived")
	}
}

func TestPhase4BRestoreChecks(t *testing.T) {
	b, f := fogBoard(t)
	if f.Discover(b, tile.Position{X: 2, Y: 3}) != nil {
		t.Fatal("discover")
	}
	original := f.Snapshot()
	for _, change := range []func(*fog.Snapshot){
		func(s *fog.Snapshot) { s.User = "bob" },
		func(s *fog.Snapshot) { s.Width++ },
		func(s *fog.Snapshot) { s.Known = nil },
		func(s *fog.Snapshot) { s.Known[6] |= 1 << 63 },
		func(s *fog.Snapshot) { s.Scouted[0] |= 1 },
		func(s *fog.Snapshot) { s.Scouted[1] = 0; s.Known[1] = 2 },
		func(s *fog.Snapshot) { delete(s.History, 65) },
		func(s *fog.Snapshot) { v := s.History[65]; v.X++; s.History[65] = v },
		func(s *fog.Snapshot) { v := s.History[65]; v.OriginOre = 1; s.History[65] = v },
	} {
		s := f.Snapshot()
		change(&s)
		if _, err := fog.Restore(b, "alice", b.Bases[0], s); err == nil {
			t.Fatal("invalid snapshot accepted", s)
		}
	}
	if !reflect.DeepEqual(original, f.Snapshot()) {
		t.Fatal("snapshot aliased state")
	}
}
