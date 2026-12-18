package fog

import (
	"slices"

	"game/internal/tile"
	"game/internal/world"
)

// ResetRegion forgets empty plains and freezes other scouted cells as history.
// Discovered cells are classified by their last view, without refreshing it.
func (f *Fog) ResetRegion(b *world.Map, ps []tile.Position) (bool, error) {
	if !f.matches(b) {
		return false, ErrInvalid
	}
	for _, p := range ps {
		if !f.contains(p) || slices.Contains(b.Bases[:], p) || b.Tiles[f.index(p)].Building == tile.Base {
			return false, ErrInvalid
		}
	}
	changed := false
	for _, p := range ps {
		i := f.index(p)
		if !f.known.has(i) {
			continue
		}
		v := f.history[i]
		if f.scouted.has(i) {
			v = f.view(i, b.Tiles[i], Discovered)
			f.scouted.unset(i)
			f.history[i] = v
			changed = true
		}
		if v.Terrain == tile.Plains && v.Building == "" && !v.InfiniteCrop && v.OriginOre == 0 && v.CrystalOre == 0 && b.Tiles[i].Occupant == (tile.Worker{}) {
			f.known.unset(i)
			delete(f.history, i)
			changed = true
		}
	}
	return changed, nil
}
