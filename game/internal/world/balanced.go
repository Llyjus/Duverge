package world

import (
	"game/internal/tile"
	"math/rand/v2"
)

// The standard board has four corner sectors, four shared borders and a 7x7 center.
func (c Config) standard() bool { return c.Balanced && c.Width == 21 && c.Height == 21 }

// Choose only connected plains, in index order before shuffling for seed replay.
func (m *Map) distribute(rng *rand.Rand) bool {
	// If water cuts off a border, open connected central lanes before placement.
	if m.tryDistribute(rng) {
		return true
	}
	for n := range m.Tiles {
		x, y := n%21, n/21
		if (x >= 9 && x <= 11 || y >= 9 && y <= 11) && m.Tiles[n].Terrain == tile.Water {
			m.Tiles[n] = tile.Tile{Terrain: tile.Plains}
		}
	}
	return m.tryDistribute(rng)
}

func (m *Map) tryDistribute(rng *rand.Rand) bool {
	reach := m.Reachable("spawn", m.Bases[0], len(m.Tiles))
	var borders [4][]int
	var center, free []int
	for n, t := range m.Tiles {
		if t.Terrain != tile.Plains || t.Building != "" || t.InfiniteCrop || t.Mine != (tile.Deposit{}) {
			continue
		}
		p := tile.Position{X: n % 21, Y: n / 21}
		if _, ok := reach[p]; !ok {
			continue
		}
		nearest := 42
		for _, b := range m.Bases {
			nearest = min(nearest, p.Distance(b))
		}
		if nearest <= 1 {
			continue
		}
		free = append(free, n)
		if nearest <= 5 {
			continue
		}
		x, y := p.X, p.Y
		switch {
		case x >= 7 && x <= 13 && y >= 7 && y <= 13:
			center = append(center, n)
		case x >= 9 && x <= 11:
			k := 0
			if y > 13 {
				k = 1
			}
			borders[k] = append(borders[k], n)
		case y >= 9 && y <= 11:
			k := 2
			if x > 13 {
				k = 3
			}
			borders[k] = append(borders[k], n)
		}
	}
	// Do not mutate the board until every quota can be filled.
	if len(free) < 48 || len(center) < 6 {
		return false
	}
	for _, pool := range borders {
		if len(pool) < 2 {
			return false
		}
	}
	place := func(pool []int, origin, crystal int) {
		rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		for _, n := range pool[:origin] {
			m.Tiles[n].Mine.OriginOre = m.Config.OriginOre
		}
		for _, n := range pool[origin : origin+crystal] {
			m.Tiles[n].Mine.CrystalOre = m.Config.CrystalOre
		}
	}
	for _, pool := range borders {
		place(pool, 1, 1)
	}
	place(center, 4, 2)
	rng.Shuffle(len(free), func(i, j int) { free[i], free[j] = free[j], free[i] })
	// Each base already has one berry bush.
	for _, kind := range []tile.CropKind{tile.Berry, tile.Wheat, tile.ExoticFruit} {
		count := 16
		if kind == tile.ExoticFruit {
			count = 2
		}
		for count > 0 {
			if len(free) == 0 {
				return false
			}
			n := free[0]
			free = free[1:]
			t := &m.Tiles[n]
			if t.Mine != (tile.Deposit{}) {
				continue
			}
			t.InfiniteCrop = true
			t.Crop = kind
			count--
		}
	}
	return true
}
