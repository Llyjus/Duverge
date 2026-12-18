// Package traversal resolves permissions at query time so losing a grant
// changes future routes without moving existing workers.
package traversal

import (
	"game/internal/tile"
	"maps"
	"unicode/utf8"
)

type Permissions struct {
	RiverCrossing map[string]map[string]bool
}

func valid(id string) bool { return id != "" && utf8.ValidString(id) }
func (p Permissions) Valid() bool {
	for player, sources := range p.RiverCrossing {
		if !valid(player) || len(sources) == 0 {
			return false
		}
		for source, active := range sources {
			if !valid(source) || !active {
				return false
			}
		}
	}
	return true
}
func (p Permissions) Clone() Permissions {
	p.RiverCrossing = maps.Clone(p.RiverCrossing)
	for player, sources := range p.RiverCrossing {
		p.RiverCrossing[player] = maps.Clone(sources)
	}
	return p
}
func (p *Permissions) GrantRiverCrossing(player, source string) bool {
	if !valid(player) || !valid(source) || p.RiverCrossing[player][source] {
		return false
	}
	if p.RiverCrossing == nil {
		p.RiverCrossing = make(map[string]map[string]bool)
	}
	if p.RiverCrossing[player] == nil {
		p.RiverCrossing[player] = map[string]bool{}
	}
	p.RiverCrossing[player][source] = true
	return true
}
func (p *Permissions) RevokeRiverCrossing(player, source string) bool {
	sources := p.RiverCrossing[player]
	if !sources[source] {
		return false
	}
	delete(sources, source)
	if len(sources) == 0 {
		delete(p.RiverCrossing, player)
	}
	return true
}
func (p Permissions) CanScout(player string, t tile.Terrain) bool { return valid(player) && t.Valid() }
func (p Permissions) CanUse(player string, t tile.Terrain) bool   { return valid(player) && t.Valid() }
func (p Permissions) CanTraverse(player string, t tile.Terrain) bool {
	return valid(player) && t.Valid() && (t != tile.Water || len(p.RiverCrossing[player]) > 0)
}
