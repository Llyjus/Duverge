package fog

import (
	"game/internal/tile"
	"game/internal/world"
)

func (f *Fog) source(b *world.Map, i int) bool {
	return f.scouted.has(i) && b.Permissions.CanTraverse(f.user, b.Tiles[i].Terrain)
}
func (f *Fog) target(b *world.Map, i int) bool {
	return !f.scouted.has(i) && b.Permissions.CanScout(f.user, b.Tiles[i].Terrain)
}

// CanScout checks at most four neighbors using current permissions.
func (f *Fog) CanScout(b *world.Map, p tile.Position) bool {
	if !f.matches(b) || !f.contains(p) || !f.target(b, f.index(p)) {
		return false
	}
	for _, q := range b.Neighbors(p) {
		if f.source(b, f.index(q)) {
			return true
		}
	}
	return false
}

// Frontier rebuilds its scratch bitset on demand. Every traversable scouted
// cell remains a source even if the route back to base was cut.
func (f *Fog) Frontier(b *world.Map) []tile.Position {
	if !f.matches(b) {
		return nil
	}
	clear(f.frontier)
	for i := range f.scouted.each {
		if !f.source(b, i) {
			continue
		}
		for _, q := range b.Neighbors(f.position(i)) {
			j := f.index(q)
			if f.target(b, j) {
				f.frontier.set(j)
			}
		}
	}
	var out []tile.Position
	for i := range f.frontier.each {
		out = append(out, f.position(i))
	}
	return out
}

func (f *Fog) RandomCandidate(b *world.Map, rng interface{ Intn(int) int }) (tile.Position, bool) {
	ps := f.Frontier(b)
	if len(ps) == 0 || rng == nil {
		return tile.Position{}, false
	}
	return ps[rng.Intn(len(ps))], true
}

// DirectedCandidate selects the closest frontier cell in Manhattan distance,
// breaking ties in row-major order.
func (f *Fog) DirectedCandidate(b *world.Map, target tile.Position) (tile.Position, bool) {
	if !f.contains(target) {
		return tile.Position{}, false
	}
	ps := f.Frontier(b)
	if len(ps) == 0 {
		return tile.Position{}, false
	}
	best := ps[0]
	for _, p := range ps[1:] {
		if p.Distance(target) < best.Distance(target) {
			best = p
		}
	}
	return best, true
}
