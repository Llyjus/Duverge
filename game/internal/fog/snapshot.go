package fog

import (
	"game/internal/tile"
	"game/internal/world"
	"maps"
	"math/bits"
	"slices"
)

// Snapshot is server-only. History contains exactly the discovered cells.
type Snapshot struct {
	User    string           `json:"user"`
	Base    tile.Position    `json:"base"`
	Width   int              `json:"width"`
	Height  int              `json:"height"`
	Known   []uint64         `json:"known"`
	Scouted []uint64         `json:"scouted"`
	History map[int]TileView `json:"history"`
}

func (f *Fog) Snapshot() Snapshot {
	return Snapshot{User: f.user, Base: f.base, Width: f.width, Height: f.height, Known: slices.Clone(f.known), Scouted: slices.Clone(f.scouted), History: maps.Clone(f.history)}
}

func Restore(b *world.Map, user string, base tile.Position, s Snapshot) (*Fog, error) {
	f, err := New(b, user, base)
	if err != nil || s.User != user || s.Base != base || s.Width != f.width || s.Height != f.height || len(s.Known) != len(f.known) || len(s.Scouted) != len(f.scouted) {
		return nil, ErrInvalid
	}
	n := len(b.Tiles)
	if rem := n % 64; rem != 0 && s.Known[n/64]>>rem != 0 {
		return nil, ErrInvalid
	}
	count := 0
	for i, w := range s.Known {
		if s.Scouted[i]&^w != 0 {
			return nil, ErrInvalid
		}
		count += bits.OnesCount64(w &^ s.Scouted[i])
	}
	if count != len(s.History) || !bitset(s.Scouted).has(f.index(base)) {
		return nil, ErrInvalid
	}
	copy(f.known, s.Known)
	copy(f.scouted, s.Scouted)
	for i, v := range s.History {
		p, ok := f.Absolute(tile.Position{X: v.X, Y: v.Y})
		if !ok || f.index(p) != i || f.Knowledge(p) != Discovered || v.Occupied ||
			v.Shared || v.BaseStatus != "" || v.Control != "" || v.TileRevision != 0 || v.ProtectedUntil != 0 || v.MineOwner || v.Knowledge != Discovered || !v.Terrain.Valid() ||
			(v.Building != "" && v.Building != tile.Base) || v.OriginOre < 0 || v.CrystalOre < 0 || v.OriginOre > b.Config.OriginOre || v.CrystalOre > b.Config.CrystalOre ||
			(v.Terrain == tile.Water && (v.InfiniteCrop || v.OriginOre != 0 || v.CrystalOre != 0)) {
			return nil, ErrInvalid
		}
		historical := tile.Tile{Terrain: v.Terrain, WaterKind: v.WaterKind}
		if !historical.ValidWaterKind() {
			return nil, ErrInvalid
		}
		v.WaterKind = historical.Kind()
		f.history[i] = v
	}
	return f, nil
}
