package instance_test

import (
	"reflect"
	"slices"
	"testing"

	"game/internal/fog"
	"game/internal/resourceevent"
	"game/internal/tile"
	"game/internal/world"
)

func TestPhase4ERegionReplay(t *testing.T) {
	for seed := range int64(40) {
		b, err := world.Generate(seed, world.DefaultConfig())
		if err != nil {
			t.Fatal(err)
		}
		f, err := fog.New(b, "u", b.Bases[0])
		if err != nil {
			t.Fatal(err)
		}
		for i := range uint64(10) {
			ps, p, ok := resourceevent.Select(b, seed, i, nil)
			qs, q, again := resourceevent.Select(b.Clone(), seed, i, nil)
			size := resourceevent.Schedule(i).Size
			if !ok || !again || p != q || !slices.Equal(ps, qs) || !slices.Contains(ps, p) || len(ps) != size*size {
				t.Fatal(seed, i)
			}
			for j, v := range ps {
				if v.X != ps[0].X+j%size || v.Y != ps[0].Y+j/size {
					t.Fatal(ps)
				}
			}
			if _, err := f.ResetRegion(b, ps); err != nil {
				t.Fatal(seed, i, err)
			}
		}
	}
}

func TestPhase4EResetAndRestore(t *testing.T) {
	c := world.DefaultConfig()
	b := &world.Map{Config: c, Tiles: make([]tile.Tile, c.Width*c.Height), Bases: [4]tile.Position{{X: 1, Y: 1}, {X: 19, Y: 1}, {X: 1, Y: 19}, {X: 19, Y: 19}}}
	for i := range b.Tiles {
		b.Tiles[i].Terrain = tile.Plains
	}
	for _, p := range b.Bases {
		b.Tiles[p.Y*c.Width+p.X].Building = tile.Base
	}
	row := b.Tiles[c.Width:]
	row[3].Terrain = tile.Hills
	row[4].InfiniteCrop = true
	row[5].Mine.CrystalOre = 25
	row[6].Occupant = tile.Worker{OwnerID: "u"}
	row[9].Terrain = tile.Water
	row[10].Mine.OriginOre = 28
	base := b.Bases[0]
	f, err := fog.New(b, "u", base)
	if err != nil {
		t.Fatal(err)
	}
	at := func(x int) tile.Position { return tile.Position{X: x, Y: 1} }
	for x := 2; x <= 9; x++ {
		if err := f.Scout(b, at(x)); err != nil {
			t.Fatal(x, err)
		}
	}
	for _, x := range []int{10, 11} {
		if err := f.Discover(b, at(x)); err != nil {
			t.Fatal(err)
		}
	}
	row[10].Mine.OriginOre = 0
	before := f.Snapshot()
	for _, bad := range []tile.Position{base, b.Bases[1], at(-1)} {
		if changed, err := f.ResetRegion(b, []tile.Position{at(2), bad}); changed || err == nil || !reflect.DeepEqual(before, f.Snapshot()) {
			t.Fatal(bad)
		}
	}
	ps := []tile.Position{at(2), at(3), at(4), at(5), at(6), at(9), at(10), at(11), at(12)}
	if changed, err := f.ResetRegion(b, ps); !changed || err != nil {
		t.Fatal(changed, err)
	}
	row[5].Mine.CrystalOre = 1
	if changed, err := f.ResetRegion(b, ps); changed || err != nil {
		t.Fatal(changed, err)
	}
	snap := f.Snapshot()
	if snap.History[c.Width+5].CrystalOre != 25 || snap.History[c.Width+10].OriginOre != 28 {
		t.Fatal(snap.History)
	}
	restored, err := fog.Restore(b, "u", base, snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []int{3, 4, 5, 6, 9, 10} {
		if restored.Knowledge(at(x)) != fog.Discovered {
			t.Fatal(x)
		}
	}
	for _, x := range []int{2, 11, 12} {
		if restored.Knowledge(at(x)) != fog.Unknown {
			t.Fatal(x)
		}
	}
	if restored.Knowledge(at(7)) != fog.Scouted || !restored.CanScout(b, at(6)) {
		t.Fatal("cut route lost its scouted frontier")
	}
}
