// Package exploration manages a player's scouting choices. The scheduler owns elapsed time.
package exploration

import (
	"errors"
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/world"
	"maps"
)

type Mode string

const (
	Random      Mode = "random"
	Manual      Mode = "manual"
	Directional Mode = "directional"
)

var ErrInvalid = errors.New("invalid exploration state or action")

// State is private to the server and its saves. Use View for network responses.
type State struct {
	Mode        Mode
	Target      *tile.Position // absolute frontier cell
	Destination *tile.Position // relative, possibly outside the map
	RNG         uint64
	Multipliers map[string]int
}

func New(seed uint64) State { return State{Mode: Random, RNG: seed} }

func (s State) Clone() State {
	if s.Target != nil {
		p := *s.Target
		s.Target = &p
	}
	if s.Destination != nil {
		p := *s.Destination
		s.Destination = &p
	}
	s.Multipliers = maps.Clone(s.Multipliers)
	return s
}

func (s State) reached(f *fog.Fog) bool {
	if s.Destination == nil {
		return false
	}
	p, ok := f.Absolute(*s.Destination)
	return ok && f.Knowledge(p) == fog.Scouted
}

// Validate checks a checkpoint after the scheduler has selected a target.
func (s State) Validate(b *world.Map, f *fog.Fog) error {
	if b == nil || f == nil || (s.Target != nil && !f.CanScout(b, *s.Target)) {
		return ErrInvalid
	}
	if s.Target == nil && len(f.Frontier(b)) != 0 {
		return ErrInvalid
	}
	if (s.Mode == Directional) != (s.Destination != nil) || s.reached(f) {
		return ErrInvalid
	}
	switch s.Mode {
	case Manual:
		if s.Target == nil {
			return ErrInvalid
		}
	case Random, Directional:
	default:
		return ErrInvalid
	}
	for source, n := range s.Multipliers {
		if !validMultiplier(source, n) {
			return ErrInvalid
		}
	}
	return nil
}

// SplitMix64 with rejection sampling. Every uint64 is a valid checkpoint.
func (s *State) index(size int) int {
	n := uint64(size)
	for {
		s.RNG += 0x9e3779b97f4a7c15
		z := s.RNG
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		z ^= z >> 31
		if z >= -n%n {
			return int(z % n)
		}
	}
}

func nearest(ps []tile.Position, b *world.Map, f *fog.Fog, d tile.Position) []tile.Position {
	// Clamping an external endpoint removes the same Manhattan distance
	// from every candidate and avoids arithmetic on extreme coordinates.
	lo, _ := f.Relative(tile.Position{})
	hi, _ := f.Relative(tile.Position{X: b.Config.Width - 1, Y: b.Config.Height - 1})
	goal, _ := f.Absolute(tile.Position{X: min(max(d.X, lo.X), hi.X), Y: min(max(d.Y, lo.Y), hi.Y)})
	best := b.Config.Width + b.Config.Height
	ties := ps[:0]
	for _, p := range ps {
		dist := p.Distance(goal)
		if dist < best {
			best = dist
			ties = ties[:0]
		}
		if dist == best {
			ties = append(ties, p)
		}
	}
	return ties
}

// Ensure preserves a valid in-flight choice without consuming randomness.
func (s *State) Ensure(b *world.Map, f *fog.Fog) bool {
	if s.reached(f) {
		s.Mode, s.Destination, s.Target = Random, nil, nil
	}
	if s.Target != nil && f.CanScout(b, *s.Target) {
		return true
	}
	s.Target = nil
	if s.Mode == Manual {
		s.Mode = Random
	}
	ps := f.Frontier(b)
	if len(ps) == 0 {
		return false
	}
	if s.Mode == Directional && s.Destination != nil {
		ps = nearest(ps, b, f, *s.Destination)
	}
	p := ps[s.index(len(ps))]
	s.Target = &p
	return true
}

func (s *State) Complete(b *world.Map, f *fog.Fog) (tile.Position, error) {
	if !s.Ensure(b, f) {
		return tile.Position{}, fog.ErrNotFrontier
	}
	p := *s.Target
	if err := f.Scout(b, p); err != nil {
		return tile.Position{}, err
	}
	s.Target = nil
	s.Ensure(b, f)
	return p, nil
}
