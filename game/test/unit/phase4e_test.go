package instance_test

import (
	"slices"
	"testing"
	"time"

	"game/internal/economy"
	"game/internal/resourceevent"
	"game/internal/tile"
	"game/internal/world"
)

func TestPhase4EScheduleAndWinner(t *testing.T) {
	for i, m := range []time.Duration{3, 6, 9, 12, 15, 18, 20, 25, 30, 35} {
		size := []int{4, 4, 4, 4, 5, 5, 6, 7, 7, 7}[i]
		e := resourceevent.Schedule(uint64(i))
		if e.At != m*time.Minute || e.Size != size || e.Resource != economy.Tier1Core+economy.ID(size-4) {
			t.Fatal(i, e)
		}
	}
	users := []string{"z", "a", "a", "b"}
	wins := map[string]int{}
	for i := range uint64(3000) {
		winner := resourceevent.Winner(7, i, users)
		if winner != resourceevent.Winner(7, i, []string{"b", "z", "a"}) {
			t.Fatal(i)
		}
		wins[winner]++
	}
	for _, u := range users {
		if wins[u] < 850 || wins[u] > 1150 {
			t.Fatal(wins)
		}
	}
	if users[0] != "z" || resourceevent.Winner(7, 0, nil) != "" {
		t.Fatal(users)
	}
}

func TestPhase4EReachabilityAndExclusions(t *testing.T) {
	c := world.DefaultConfig()
	w := c.Width
	b := &world.Map{Config: c, Tiles: make([]tile.Tile, w*c.Height), Bases: [4]tile.Position{{X: 1, Y: 1}, {X: 19, Y: 1}, {X: 1, Y: 19}, {X: 19, Y: 19}}}
	for i := range b.Tiles {
		b.Tiles[i].Terrain = tile.Water
	}
	for _, p := range b.Bases {
		b.Tiles[p.Y*w+p.X] = tile.Tile{Terrain: tile.Plains, Building: tile.Base}
	}
	b.Tiles[10*w+10] = tile.Tile{Terrain: tile.Plains}
	b.Tiles[w+2] = tile.Tile{Terrain: tile.Plains, InfiniteCrop: true}
	b.Tiles[w+3] = tile.Tile{Terrain: tile.Hills, Mine: tile.Deposit{OriginOre: 1}}
	b.Tiles[w+4] = tile.Tile{Terrain: tile.Plains, Occupant: tile.Worker{OwnerID: "u"}}
	b.Tiles[w+5] = tile.Tile{Terrain: tile.Plains, Building: "hut"}
	b.Tiles[w+6] = tile.Tile{Terrain: tile.Hills}
	for seed := range int64(100) {
		ps, p, ok := resourceevent.Select(b, seed, 0, nil)
		if !ok || p != (tile.Position{X: 6, Y: 1}) || len(ps) != 16 || !slices.Contains(ps, p) {
			t.Fatal(seed, ps, p)
		}
		for _, base := range b.Bases {
			if slices.Contains(ps, base) {
				t.Fatal(base)
			}
		}
	}
	if _, _, ok := resourceevent.Select(b, 42, 0, map[int]economy.ID{w + 6: economy.ManaStone}); ok {
		t.Fatal("no free reachable land")
	}
}
