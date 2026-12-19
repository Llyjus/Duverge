package battle

import (
	"bytes"
	"encoding/json"
	"game/internal/tile"
	"io"
	"strconv"
)

// ParseAttack accepts only a relative position, never a client-supplied target identity.
func ParseAttack(data []byte) (tile.Position, error) {
	var p tile.Position
	if len(data) > 256 {
		return p, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if x, e := d.Token(); e != nil || x != json.Delim('{') {
		return p, ErrInvalid
	}
	fields := map[string]*int{"x": &p.X, "y": &p.Y}
	for d.More() {
		key, e := d.Token()
		k, ok := key.(string)
		if e != nil || !ok || fields[k] == nil {
			return p, ErrInvalid
		}
		raw, e := d.Token()
		v, ok := raw.(json.Number)
		if e != nil || !ok {
			return p, ErrInvalid
		}
		n, e := strconv.Atoi(v.String())
		if e != nil {
			return p, ErrInvalid
		}
		*fields[k] = n
		delete(fields, k)
	}
	if x, e := d.Token(); e != nil || x != json.Delim('}') || len(fields) > 0 {
		return p, ErrInvalid
	}
	if _, e := d.Token(); e != io.EOF {
		return p, ErrInvalid
	}
	return p, nil
}
