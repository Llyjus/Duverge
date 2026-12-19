package world

import (
	"game/internal/character"
	"game/internal/maptheme"
	"game/internal/tile"
	"game/internal/traversal"
	"math/rand/v2"
	"unicode/utf8"
)

func Generate(seed int64, c Config) (*Map, error) {
	if !c.Valid() {
		return nil, ErrInvalid
	}
	rng := rand.New(rand.NewPCG(uint64(seed), 2))
	m := &Map{Seed: seed, Theme: maptheme.Pick(seed), Config: c, Tiles: make([]tile.Tile, c.Width*c.Height)}
	for i := range m.Tiles {
		t := tile.Plains
		switch n := rng.IntN(100); {
		case n < 17:
			t = tile.Water
		case !c.Balanced && n < 42:
			t = tile.Hills
		}
		m.Tiles[i].Terrain = t
	}
	// Independent corner offsets keep even the closest possible pair apart.
	offset := func(size int) int {
		limit := (size - 1 - c.MinBaseDistance) / 2
		if c.standard() {
			limit = min(limit, 3)
		}
		return 1 + rng.IntN(limit)
	}
	for slot := range m.Bases {
		x, y := offset(c.Width), offset(c.Height)
		dx, dy := 1, 1
		if slot&1 != 0 {
			x, dx = c.Width-1-x, -1
		}
		if slot&2 != 0 {
			y, dy = c.Height-1-y, -1
		}
		base := tile.Position{X: x, Y: y}
		m.Bases[slot] = base
		m.Tiles[m.index(base)] = tile.Tile{Terrain: tile.Plains, Building: tile.Base}
		// Local axes point inward. The crop and water sit on opposite
		// outer edges, so the shared path cannot erase the water source.
		swap := rng.IntN(2) == 0
		cell := func(a, b int) *tile.Tile {
			if swap {
				a, b = b, a
			}
			return &m.Tiles[(y+dy*b)*c.Width+x+dx*a]
		}
		distance := func() int { return 1 + rng.IntN(min(c.ResourceRadius, 3)) }
		*cell(0, -1) = tile.Tile{Terrain: tile.Plains, InfiniteCrop: true}
		if c.Balanced {
			cell(0, -1).Crop = tile.Berry
		}
		w := distance()
		for i := 1; i < w; i++ {
			cell(-1, i-1).Terrain = tile.Plains
		}
		cell(-1, w-1).Terrain = tile.Water
		if c.SeaPercent > 0 {
			cell(-1, w-1).WaterKind = tile.Fresh
		}
		if c.standard() {
			// Inward axes stay inside this corner. Keep a land route to both deposits.
			n := distance()
			for step := 1; step <= n; step++ {
				cell(0, step).Terrain = tile.Plains
			}
			cell(0, n).Mine.OriginOre = c.OriginOre
			for step := 1; step <= 5; step++ {
				cell((step+1)/2, step/2).Terrain = tile.Plains
			}
			cell(3, 2).Mine.OriginOre = c.OriginOre
		} else {
			for axis, deposit := range []tile.Deposit{{OriginOre: c.OriginOre}, {CrystalOre: c.CrystalOre}} {
				n := distance()
				for i := 1; i <= n; i++ {
					t := cell(i*axis, i*(1-axis))
					t.Terrain = tile.Plains
					if i == n {
						if !c.Balanced {
							t.Terrain = tile.Hills
						}
						t.Mine = deposit
					}
				}
			}
		}
		// A monotone route towards the common center cannot touch outward water.
		for x != c.Width/2 || y != c.Height/2 {
			if y == c.Height/2 || x != c.Width/2 && rng.IntN(2) == 0 {
				x += dx
			} else {
				y += dy
			}
			t := &m.Tiles[y*c.Width+x]
			if t.Terrain == tile.Water {
				t.Terrain = tile.Plains
			}
		}
	}
	if c.standard() {
		if !m.distribute(rng) {
			return nil, ErrInvalid
		}
	} else {
		// Scatter additional resources without changing any guaranteed starts.
		for i := range m.Tiles {
			t := &m.Tiles[i]
			if t.Terrain == tile.Water || t.InfiniteCrop || t.Mine != (tile.Deposit{}) {
				continue
			}
			pos := tile.Position{X: i % c.Width, Y: i / c.Width}
			near := false
			for _, base := range m.Bases {
				if pos.Distance(base) <= 1 {
					near = true
					break
				}
			}
			if near {
				continue
			}
			switch n := rng.IntN(100); {
			case n < c.CropPercent:
				t.InfiniteCrop = true
				if c.Balanced {
					t.Crop = tile.Berry
				}
			case n < c.CropPercent+c.MinePercent:
				if rng.IntN(2) == 0 {
					t.Mine.OriginOre = c.OriginOre
				} else {
					t.Mine.CrystalOre = c.CrystalOre
				}
			}
		}
	}
	rng.Shuffle(len(m.Bases), func(i, j int) { m.Bases[i], m.Bases[j] = m.Bases[j], m.Bases[i] })
	// Do not consume any draws from the terrain, resources or spawn sequence.
	seas := rand.New(rand.NewPCG(uint64(seed), 3))
	for i := range m.Tiles {
		t := &m.Tiles[i]
		if c.SeaPercent == 0 || t.Terrain != tile.Water || t.WaterKind == tile.Fresh {
			continue
		}
		t.WaterKind = tile.Fresh
		if seas.IntN(100) < c.SeaPercent {
			t.WaterKind = tile.Sea
		}
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Map) Validate() error {
	if m == nil || !m.Config.Valid() || len(m.Tiles) != m.Config.Width*m.Config.Height || m.Theme != maptheme.Pick(m.Seed) || !m.Permissions.Valid() {
		return ErrInvalid
	}
	seen := map[string]bool{}
	bound := map[string]bool{}
	recordWorker := func(t tile.Tile, w tile.Worker) bool {
		if w.CharacterID == "" || w.OwnerID == "" || !utf8.ValidString(w.CharacterID) || !utf8.ValidString(w.OwnerID) ||
			seen[w.CharacterID] || !workplace(t) || w.Profession != character.Production || w.WaterBound != t.IsFreshWater() || w.WaterBound && bound[w.OwnerID] {
			return false
		}
		seen[w.CharacterID] = true
		if w.WaterBound {
			bound[w.OwnerID] = true
		}
		return true
	}
	bases := 0
	for _, t := range m.Tiles {
		if !t.ValidWaterKind() || t.Terrain == tile.Water && (t.InfiniteCrop || t.Mine != (tile.Deposit{})) {
			return ErrInvalid
		}
		if !t.Terrain.Valid() || t.Mine.OriginOre < 0 || t.Mine.CrystalOre < 0 || t.Mine.OriginOre > m.Config.OriginOre || t.Mine.CrystalOre > m.Config.CrystalOre {
			return ErrInvalid
		}
		if t.Building != "" {
			if t.Building != tile.Base {
				return ErrInvalid
			}
			bases++
		}
		if t.Occupant != (tile.Worker{}) && !recordWorker(t, t.Occupant) {
			return ErrInvalid
		}
	}
	for owner, binding := range m.WaterWorkers {
		t, ok := m.At(binding.Position)
		if !ok || !t.IsFreshWater() || binding.Worker.OwnerID != owner || !recordWorker(t, binding.Worker) {
			return ErrInvalid
		}
	}
	if bases != len(m.Bases) {
		return ErrInvalid
	}
	// Starting guarantees never depend on a player's temporary abilities.
	var rules traversal.Permissions
	connected := m.reachable(rules, "spawn", m.Bases[0], len(m.Tiles))
	for i, p := range m.Bases {
		t, ok := m.At(p)
		if !ok || t.Building != tile.Base || !rules.CanTraverse("spawn", t.Terrain) {
			return ErrInvalid
		}
		if _, ok := connected[p]; !ok {
			return ErrInvalid
		}
		for _, other := range m.Bases[:i] {
			if p.Distance(other) < m.Config.MinBaseDistance {
				return ErrInvalid
			}
		}
		crops, exits := 0, 0
		var water, origin, crystal bool
		for q, d := range m.reachable(rules, "spawn", p, m.Config.ResourceRadius) {
			t := m.Tiles[m.index(q)]
			if d == 0 || !rules.CanUse("spawn", t.Terrain) {
				continue
			}
			if d == 1 && rules.CanTraverse("spawn", t.Terrain) {
				exits++
				if t.InfiniteCrop {
					crops++
				}
			}
			water = water || t.IsFreshWater()
			origin = origin || t.Mine.OriginOre > 0
			crystal = crystal || t.Mine.CrystalOre > 0
		}
		if crops != 1 || exits < 2 || !water || !origin || (!m.Config.standard() && !crystal) {
			return ErrInvalid
		}
	}
	return nil
}
