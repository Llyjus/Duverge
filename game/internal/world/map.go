package world

import (
	"errors"
	"game/internal/character"
	"game/internal/maptheme"
	"game/internal/tile"
	"game/internal/traversal"
	"maps"
	"slices"
)

var (
	ErrInvalid    = errors.New("invalid world map")
	ErrAssignment = errors.New("invalid tile assignment")
)

type Config struct {
	Balanced                                       bool `json:",omitempty"` // Absent in legacy seed records.
	SeaPercent                                     int  `json:",omitempty"`
	CropPercent, MinePercent                       int
	Width, Height, MinBaseDistance, ResourceRadius int
	OriginOre, CrystalOre                          int64
}

func DefaultConfig() Config {
	return Config{Balanced: true, SeaPercent: 50, CropPercent: 5, MinePercent: 8, Width: 21, Height: 21, MinBaseDistance: 8, ResourceRadius: 4, OriginOre: 30, CrystalOre: 30}
}
func (c Config) Valid() bool {
	// Each corner requires a one-cell margin. Bound allocations before multiplying.
	return c.SeaPercent >= 0 && c.SeaPercent <= 100 && c.Width >= 11 && c.Height >= 11 && c.Width <= 1024 && c.Height <= 1024 &&
		c.MinBaseDistance >= 8 && min(c.Width, c.Height)-3 >= c.MinBaseDistance &&
		c.ResourceRadius >= 1 && c.OriginOre > 0 && c.CrystalOre > 0 &&
		c.CropPercent >= 0 && c.MinePercent >= 0 && c.CropPercent <= 100 && c.MinePercent <= 100-c.CropPercent
}

type WaterBinding struct {
	Position tile.Position
	Worker   tile.Worker
}
type Map struct {
	WaterWorkers map[string]WaterBinding `json:",omitempty"`
	Seed         int64
	Theme        maptheme.ID
	Config       Config
	Bases        [4]tile.Position
	BaseCount    int `json:",omitempty"`
	Tiles        []tile.Tile
	Permissions  traversal.Permissions
}

// ActiveBases excludes unused spawn slots in short custom matches.
// Legacy boards without a count use every generated position.
func (m *Map) ActiveBases() []tile.Position {
	if m.BaseCount > 0 && m.BaseCount < len(m.Bases) {
		return m.Bases[:m.BaseCount]
	}
	return m.Bases[:]
}

func (m *Map) Clone() *Map {
	if m == nil {
		return nil
	}
	out := *m
	out.WaterWorkers = maps.Clone(m.WaterWorkers)
	out.Tiles = slices.Clone(m.Tiles)
	out.Permissions = m.Permissions.Clone()
	return &out
}
func (m *Map) index(p tile.Position) int { return p.Y*m.Config.Width + p.X }
func (m *Map) At(p tile.Position) (tile.Tile, bool) {
	if m == nil || p.X < 0 || p.Y < 0 || p.X >= m.Config.Width || p.Y >= m.Config.Height {
		return tile.Tile{}, false
	}
	return m.Tiles[m.index(p)], true
}
func (m *Map) Neighbors(p tile.Position) []tile.Position {
	if _, ok := m.At(p); !ok {
		return nil
	}
	out := make([]tile.Position, 0, 4)
	for _, q := range [...]tile.Position{{X: p.X - 1, Y: p.Y}, {X: p.X + 1, Y: p.Y}, {X: p.X, Y: p.Y - 1}, {X: p.X, Y: p.Y + 1}} {
		if _, ok := m.At(q); ok {
			out = append(out, q)
		}
	}
	return out
}

// Reachable returns minimum distances including terminal cells. Only cells
// with traversal permission can extend a route.
func (m *Map) Reachable(player string, start tile.Position, limit int) map[tile.Position]int {
	return m.reachable(m.Permissions, player, start, limit)
}
func (m *Map) reachable(rules traversal.Permissions, player string, start tile.Position, limit int) map[tile.Position]int {
	t, ok := m.At(start)
	if !ok || limit < 0 || !rules.CanScout(player, t.Terrain) {
		return nil
	}
	dist := map[tile.Position]int{start: 0}
	queue := []tile.Position{start}
	for i := 0; i < len(queue); i++ {
		p := queue[i]
		if dist[p] >= limit || !rules.CanTraverse(player, m.Tiles[m.index(p)].Terrain) {
			continue
		}
		for _, q := range m.Neighbors(p) {
			if _, seen := dist[q]; seen || !rules.CanScout(player, m.Tiles[m.index(q)].Terrain) {
				continue
			}
			dist[q] = dist[p] + 1
			queue = append(queue, q)
		}
	}
	return dist
}

func workplace(t tile.Tile) bool {
	if t.Terrain == tile.Water {
		return t.IsFreshWater()
	}
	return t.InfiniteCrop || t.Mine.OriginOre > 0 || t.Mine.CrystalOre > 0
}

// Assign records occupancy only. The caller checks the player's route and roster.
func (m *Map) Assign(p tile.Position, c character.Instance) error {
	t, ok := m.At(p)
	if !ok || c.Validate() != nil || c.Status != character.Idle || !t.IsFreshWater() && t.Occupant.CharacterID != "" || !m.Permissions.CanUse(c.OwnerID, t.Terrain) {
		return ErrAssignment
	}
	bound := t.Terrain == tile.Water
	if !workplace(t) || c.Template.Profession != character.Production {
		return ErrAssignment
	}
	for _, other := range m.Tiles {
		if other.Occupant.CharacterID == c.ID || bound && other.Occupant.WaterBound && other.Occupant.OwnerID == c.OwnerID {
			return ErrAssignment
		}
	}
	for owner, binding := range m.WaterWorkers {
		if binding.Worker.CharacterID == c.ID || bound && owner == c.OwnerID {
			return ErrAssignment
		}
	}
	w := tile.Worker{OwnerID: c.OwnerID, CharacterID: c.ID, Profession: c.Template.Profession, WaterBound: bound}
	if bound {
		if m.WaterWorkers == nil {
			m.WaterWorkers = make(map[string]WaterBinding)
		}
		m.WaterWorkers[c.OwnerID] = WaterBinding{Position: p, Worker: w}
	} else {
		m.Tiles[m.index(p)].Occupant = w
	}
	return nil
}
func (m *Map) Recall(p tile.Position, id string) error {
	t, ok := m.At(p)
	if !ok || id == "" || t.Occupant.CharacterID != id || t.Occupant.WaterBound {
		return ErrAssignment
	}
	m.Tiles[m.index(p)].Occupant = tile.Worker{}
	return nil
}

// WaterWorker also reads single-occupant water from older checkpoints.
func (m *Map) WaterWorker(owner string) (tile.Position, tile.Worker, bool) {
	if binding, ok := m.WaterWorkers[owner]; ok {
		return binding.Position, binding.Worker, true
	}
	for i, t := range m.Tiles {
		if t.Occupant.WaterBound && t.Occupant.OwnerID == owner {
			return tile.Position{X: i % m.Config.Width, Y: i / m.Config.Width}, t.Occupant, true
		}
	}
	return tile.Position{}, tile.Worker{}, false
}
