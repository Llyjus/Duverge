package production

import (
	"bytes"
	"encoding/json"
	"game/internal/tile"
	"io"
	"strconv"
)

type Action struct {
	ID       string
	Revision uint64
	From, To tile.Position
}

func IsAction(kind string) bool {
	switch kind {
	case "assignProduction", "contestResource", "replaceProduction", "recallProduction", "transferProduction", "swapProduction":
		return true
	}
	return false
}

// Require each key exactly once unless explicitly marked optional.
func object(d *json.Decoder, fields map[string]func() bool, optional ...string) bool {
	if x, e := d.Token(); e != nil || x != json.Delim('{') {
		return false
	}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return false
		}
		key, ok := k.(string)
		if !ok || fields[key] == nil || !fields[key]() {
			return false
		}
		delete(fields, key)
	}
	x, e := d.Token()
	for _, key := range optional {
		delete(fields, key)
	}
	return len(fields) == 0 && e == nil && x == json.Delim('}')
}
func ParseAction(kind string, raw []byte) (Action, error) {
	var a Action
	if len(raw) > 512 || !IsAction(kind) {
		return a, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	coord := func(out *int) func() bool {
		return func() bool {
			x, e := d.Token()
			n, ok := x.(json.Number)
			if e != nil || !ok {
				return false
			}
			v, e := strconv.Atoi(n.String())
			*out = v
			return e == nil
		}
	}
	point := func(p *tile.Position) map[string]func() bool {
		return map[string]func() bool{"x": coord(&p.X), "y": coord(&p.Y)}
	}
	fields := point(&a.To)
	switch kind {
	case "assignProduction", "contestResource", "replaceProduction":
		fields["character_id"] = func() bool {
			if d.Decode(&a.ID) != nil {
				return false
			}
			n, e := strconv.ParseUint(a.ID, 10, 64)
			return e == nil && n > 0 && strconv.FormatUint(n, 10) == a.ID
		}
	case "recallProduction":
		fields = point(&a.From)
	default:
		fields = map[string]func() bool{"from": func() bool { return object(d, point(&a.From)) }, "to": func() bool { return object(d, point(&a.To)) }}
	}
	if kind == "assignProduction" || kind == "contestResource" {
		fields["tile_revision"] = func() bool {
			token, err := d.Token()
			n, ok := token.(json.Number)
			if err != nil || !ok {
				return false
			}
			a.Revision, err = strconv.ParseUint(n.String(), 10, 64)
			return err == nil && a.Revision > 0
		}
	}
	if !object(d, fields, "tile_revision") {
		return Action{}, ErrInvalid
	}
	if _, e := d.Token(); e != io.EOF {
		return Action{}, ErrInvalid
	}
	return a, nil
}
