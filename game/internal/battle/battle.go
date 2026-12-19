// Package battle models two private selections. The caller owns deadlines,
// character availability, power calculations and settlement.
package battle

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid battle or action")

type Match struct {
	ID, Kind string
	Due      time.Time
	Sides    [2]Side
}

type Side struct {
	User      string
	IDs       []string
	Confirmed bool
}

func New(id, kind, a, b string, due time.Time) (Match, error) {
	m := Match{ID: id, Kind: kind, Due: due, Sides: [2]Side{{User: a}, {User: b}}}
	if !m.Valid() {
		return Match{}, ErrInvalid
	}
	return m, nil
}

func validName(s string) bool { return s != "" && utf8.ValidString(s) }

func validSerial(s string) bool {
	n, err := strconv.ParseUint(s, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == s
}

func (s Side) valid() bool {
	if !validName(s.User) {
		return false
	}
	seen := make(map[string]bool, len(s.IDs))
	for _, id := range s.IDs {
		serial, ok := strings.CutPrefix(id, s.User+":")
		if !ok || !validSerial(serial) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (m Match) Valid() bool {
	return validName(m.ID) && (m.Kind == "contest" || m.Kind == "siege") && !m.Due.IsZero() &&
		m.Sides[0].User != m.Sides[1].User && m.Sides[0].valid() && m.Sides[1].valid()
}

func (m Match) Index(user string) int {
	for i, s := range m.Sides {
		if user != "" && s.User == user {
			return i
		}
	}
	return -1
}

func (m Match) Ready() bool { return m.Sides[0].Confirmed && m.Sides[1].Confirmed }

// Apply returns an independent snapshot on success. Famine is an internal
// event and may remove even a frozen selection without changing its lock.
func (m Match) Apply(user, action string, ids []string) (Match, error) {
	i := m.Index(user)
	if i < 0 || !m.Valid() || (action != "deploy" && len(ids) != 0) {
		return m, ErrInvalid
	}
	s := m.Sides[i]
	if s.Confirmed && action != "famine" {
		return m, ErrInvalid
	}
	switch action {
	case "deploy":
		s.IDs = ids
		if ids == nil || !s.valid() {
			return m, ErrInvalid
		}
	case "confirm":
		s.Confirmed = true
	case "abandon":
		s.IDs = nil
		s.Confirmed = true
	case "famine":
		s.IDs = nil
	default:
		return m, ErrInvalid
	}
	m.Sides[i] = s
	for j := range m.Sides {
		m.Sides[j].IDs = slices.Clone(m.Sides[j].IDs)
	}
	return m, nil
}
