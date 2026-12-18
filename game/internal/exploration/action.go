package exploration

import (
	"bytes"
	"encoding/json"
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/world"
	"io"
	"strconv"
)

type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}
type View struct {
	Mode        Mode   `json:"mode"`
	Target      *Point `json:"target,omitempty"`
	Destination *Point `json:"destination,omitempty"`
}

func (s State) View(f *fog.Fog) View {
	v := View{Mode: s.Mode}
	if s.Target != nil {
		if p, ok := f.Relative(*s.Target); ok {
			v.Target = &Point{X: p.X, Y: p.Y}
		}
	}
	if p := s.Destination; p != nil {
		v.Destination = &Point{X: p.X, Y: p.Y}
	}
	return v
}

// Read tokens to reject repeated fields, case aliases, null and non-integers.
func parse(raw []byte) (Mode, tile.Position, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var mode Mode
	var p tile.Position
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return "", p, ErrInvalid
	}
	seen := map[string]bool{}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return "", p, ErrInvalid
		}
		seen[name] = true
		value, err := dec.Token()
		if err != nil {
			return "", p, ErrInvalid
		}
		switch name {
		case "mode":
			text, ok := value.(string)
			if !ok {
				return "", p, ErrInvalid
			}
			mode = Mode(text)
		case "x", "y":
			number, ok := value.(json.Number)
			if !ok {
				return "", p, ErrInvalid
			}
			n, err := strconv.Atoi(string(number))
			if err != nil {
				return "", p, ErrInvalid
			}
			if name == "x" {
				p.X = n
			} else {
				p.Y = n
			}
		default:
			return "", p, ErrInvalid
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return "", p, ErrInvalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", p, ErrInvalid
	}
	if (mode == Random && len(seen) == 1) || ((mode == Manual || mode == Directional) && len(seen) == 3) {
		return mode, p, nil
	}
	return "", p, ErrInvalid
}

func (s *State) Apply(b *world.Map, f *fog.Fog, raw []byte) error {
	if len(raw) > 256 {
		return ErrInvalid
	}
	mode, p, err := parse(raw)
	if err != nil || b == nil || f == nil {
		return ErrInvalid
	}
	next := *s
	next.Mode, next.Target, next.Destination = mode, nil, nil
	switch mode {
	case Manual:
		q, ok := f.Absolute(p)
		if !ok || !f.CanScout(b, q) {
			return ErrInvalid
		}
		next.Target = &q
	case Directional:
		next.Destination = &p
		if s.Mode == Directional && s.Destination != nil && *s.Destination == p {
			next.Target = s.Target
		}
	case Random:
		if s.Mode == Random {
			next.Target = s.Target
		}
	}
	next.Ensure(b, f)
	*s = next
	return nil
}
