// Package fog holds one player's knowledge. All simulation positions are
// absolute. Only TileView crosses the client boundary.
package fog

import (
	"errors"
	"game/internal/tile"
	"game/internal/world"
	"maps"
	"math/bits"
	"slices"
	"unicode/utf8"
)

var (
	ErrInvalid     = errors.New("invalid fog state or coordinate")
	ErrNotFrontier = errors.New("tile is not on the scouting frontier")
)

type Knowledge string

const (
	Unknown    Knowledge = "unknown"
	Discovered Knowledge = "discovered"
	Scouted    Knowledge = "scouted"
)

type TileView struct {
	Shared         bool           `json:"shared,omitempty"`
	BaseStatus     string         `json:"base_status,omitempty"`
	Control        string         `json:"control,omitempty"`
	TileRevision   uint64         `json:"tile_revision,omitempty"`
	ProtectedUntil int64          `json:"protected_until_unix_ms,omitempty"`
	MineOwner      bool           `json:"controlled_by_me,omitempty"`
	Occupied       bool           `json:"occupied,omitempty"`
	WaterKind      tile.WaterKind `json:"water_kind,omitempty"`
	X              int            `json:"x"`
	Y              int            `json:"y"`
	Knowledge      Knowledge      `json:"knowledge"`
	Terrain        tile.Terrain   `json:"terrain"`
	Building       tile.Building  `json:"building"`
	Crop           tile.CropKind  `json:"crop_kind,omitempty"`
	InfiniteCrop   bool           `json:"infinite_crop"`
	OriginOre      int64          `json:"origin_ore"`
	CrystalOre     int64          `json:"crystal_ore"`
}

type bitset []uint64

func (b bitset) has(i int) bool { return b[i/64]&(uint64(1)<<(i%64)) != 0 }
func (b bitset) set(i int)      { b[i/64] |= uint64(1) << (i % 64) }
func (b bitset) unset(i int)    { b[i/64] &^= uint64(1) << (i % 64) }
func (b bitset) each(yield func(int) bool) {
	for i, w := range b {
		for ; w != 0; w &= w - 1 {
			if !yield(i*64 + bits.TrailingZeros64(w)) {
				return
			}
		}
	}
}

type Fog struct {
	user                     string
	base                     tile.Position
	width, height            int
	known, scouted, frontier bitset
	history                  map[int]TileView
}

func (f *Fog) matches(b *world.Map) bool {
	return f != nil && b != nil && f.width == b.Config.Width && f.height == b.Config.Height && len(b.Tiles) == f.width*f.height
}

func New(b *world.Map, user string, base tile.Position) (*Fog, error) {
	if b == nil || !b.Config.Valid() || len(b.Tiles) != b.Config.Width*b.Config.Height || user == "" || !utf8.ValidString(user) || !slices.Contains(b.Bases[:], base) {
		return nil, ErrInvalid
	}
	if t, ok := b.At(base); !ok || t.Building != tile.Base || !b.Permissions.CanTraverse(user, t.Terrain) {
		return nil, ErrInvalid
	}
	n := (len(b.Tiles) + 63) / 64
	f := &Fog{user: user, base: base, width: b.Config.Width, height: b.Config.Height, known: make(bitset, n), scouted: make(bitset, n), frontier: make(bitset, n), history: make(map[int]TileView)}
	f.mark(f.index(base))
	for _, p := range b.Neighbors(base) {
		if b.Tiles[f.index(p)].InfiniteCrop {
			f.mark(f.index(p))
		}
	}
	return f, nil
}

func (f *Fog) Clone() *Fog {
	if f == nil {
		return nil
	}
	out := *f
	out.known = slices.Clone(f.known)
	out.scouted = slices.Clone(f.scouted)
	out.frontier = make(bitset, len(f.frontier))
	out.history = maps.Clone(f.history)
	return &out
}

func (f *Fog) contains(p tile.Position) bool {
	return p.X >= 0 && p.Y >= 0 && p.X < f.width && p.Y < f.height
}
func (f *Fog) index(p tile.Position) int    { return p.Y*f.width + p.X }
func (f *Fog) position(i int) tile.Position { return tile.Position{X: i % f.width, Y: i / f.width} }
func (f *Fog) Relative(p tile.Position) (tile.Position, bool) {
	if !f.contains(p) {
		return tile.Position{}, false
	}
	return tile.Position{X: p.X - f.base.X, Y: p.Y - f.base.Y}, true
}
func (f *Fog) Absolute(p tile.Position) (tile.Position, bool) {
	// Check bounds before adding the base to untrusted coordinates.
	if p.X < -f.base.X || p.X >= f.width-f.base.X || p.Y < -f.base.Y || p.Y >= f.height-f.base.Y {
		return tile.Position{}, false
	}
	return tile.Position{X: p.X + f.base.X, Y: p.Y + f.base.Y}, true
}
func (f *Fog) Knowledge(p tile.Position) Knowledge {
	if !f.contains(p) || !f.known.has(f.index(p)) {
		return Unknown
	}
	if f.scouted.has(f.index(p)) {
		return Scouted
	}
	return Discovered
}

func (f *Fog) view(i int, t tile.Tile, k Knowledge) TileView {
	p, _ := f.Relative(f.position(i))
	return TileView{Occupied: k == Scouted && t.Occupant.CharacterID != "", X: p.X, Y: p.Y, Knowledge: k, Terrain: t.Terrain, WaterKind: t.Kind(), Building: t.Building, Crop: t.Crop, InfiniteCrop: t.InfiniteCrop, OriginOre: t.Mine.OriginOre, CrystalOre: t.Mine.CrystalOre}
}

func (f *Fog) Tiles(b *world.Map) []TileView {
	if !f.matches(b) {
		return nil
	}
	var out []TileView
	for i := range f.known.each {
		if f.scouted.has(i) {
			out = append(out, f.view(i, b.Tiles[i], Scouted))
		} else {
			out = append(out, f.history[i])
		}
	}
	return out
}

func (f *Fog) Discover(b *world.Map, p tile.Position) error {
	if !f.matches(b) || !f.contains(p) {
		return ErrInvalid
	}
	i := f.index(p)
	if !f.known.has(i) {
		f.history[i] = f.view(i, b.Tiles[i], Discovered)
		f.known.set(i)
	}
	return nil
}

func (f *Fog) mark(i int) {
	f.known.set(i)
	f.scouted.set(i)
	delete(f.history, i)
}

func (f *Fog) Scout(b *world.Map, p tile.Position) error {
	if !f.CanScout(b, p) {
		return ErrNotFrontier
	}
	f.mark(f.index(p))
	return nil
}

func (f *Fog) CanUse(b *world.Map, p tile.Position) bool {
	return f.matches(b) && f.Knowledge(p) == Scouted && b.Permissions.CanUse(f.user, b.Tiles[f.index(p)].Terrain)
}

func (f *Fog) Hide(b *world.Map, p tile.Position) error { return f.HideRegion(b, []tile.Position{p}) }

// HideRegion validates the whole effect before changing any tile.
func (f *Fog) HideRegion(b *world.Map, ps []tile.Position) error {
	if !f.matches(b) {
		return ErrInvalid
	}
	for _, p := range ps {
		if !f.contains(p) {
			return ErrInvalid
		}
	}
	for _, p := range ps {
		if p == f.base || b.Tiles[f.index(p)].Building == tile.Base {
			continue
		}
		i := f.index(p)
		f.known.unset(i)
		f.scouted.unset(i)
		delete(f.history, i)
	}
	return nil
}
