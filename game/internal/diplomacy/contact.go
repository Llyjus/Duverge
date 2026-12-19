// Package diplomacy records permanent first contact between players.
package diplomacy

import (
	"errors"
	"strings"
	"time"

	"game/internal/tile"
)

const maxPairs = 6 // Four players can form six unordered pairs.

type Record struct {
	Discoverer, Other, Cause string
	Position                 tile.Position
	At                       time.Time
}

type Contacts []Record

// Find preserves the original discovery direction for either query order.
func (c Contacts) Find(a, b string) (Record, bool) {
	for _, r := range c {
		if (r.Discoverer == a && r.Other == b) || (r.Discoverer == b && r.Other == a) {
			return r, true
		}
	}
	return Record{}, false
}

func (r Record) valid() bool {
	if strings.TrimSpace(r.Discoverer) == "" || strings.TrimSpace(r.Other) == "" || r.Discoverer == r.Other {
		return false
	}
	switch r.Cause {
	case "legacy":
		return r.Position == (tile.Position{}) && r.At.IsZero()
	case "base", "production", "contest", "ability":
		return r.Position.X >= 0 && r.Position.Y >= 0 && r.At.After(time.Unix(0, 0))
	default:
		return false
	}
}

func (c Contacts) Valid() bool {
	if len(c) > maxPairs {
		return false
	}
	for i, r := range c {
		if !r.valid() {
			return false
		}
		if _, found := c[:i].Find(r.Discoverer, r.Other); found {
			return false
		}
	}
	return true
}

// Add leaves existing snapshots and the first discovery unchanged.
func (c Contacts) Add(r Record) (Contacts, error) {
	if _, found := c.Find(r.Discoverer, r.Other); found {
		return c, nil
	}
	if len(c) >= maxPairs || !r.valid() || !c.Valid() {
		return c, errors.New("invalid first contact")
	}
	return append(c[:len(c):len(c)], r), nil
}
