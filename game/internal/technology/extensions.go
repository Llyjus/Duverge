package technology

import (
	"game/internal/economy"
	"strings"
	"time"
	"unicode/utf8"
)

// Providers only resolve effect identifiers. Implementations must not
// mutate external state, perform I/O or call back into the match. The
// recorded identifiers become visible only after a successful commit.
type LevelProvider interface {
	LevelEffect(user string, level int) (string, error)
}
type CatalystProvider interface {
	SpecialTechnology(user string, level int, id, source string) (string, error)
}
type Providers struct {
	Levels    LevelProvider
	Catalysts CatalystProvider
	Mutations MutationProvider
}

func validID(s string) bool {
	return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s && utf8.ValidString(s)
}

func validExtensions(s State) bool {
	for id, source := range s.Catalysts {
		if !validID(id) || !validID(source) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, u := range s.History {
		if u.BaseEffect != "" && !validID(u.BaseEffect) {
			return false
		}
		if u.CatalystID == "" {
			if u.Source != "" || u.Special != "" {
				return false
			}
			continue
		}
		if seen[u.CatalystID] || s.Catalysts[u.CatalystID] != "" || !validID(u.CatalystID) || !validID(u.Source) || !validID(u.Special) {
			return false
		}
		seen[u.CatalystID] = true
	}
	return true
}

func (s State) Grant(id, source string) (State, error) {
	if !validID(id) || !validID(source) || s.Catalysts[id] != "" {
		return s, ErrInvalid
	}
	next := s.Clone()
	if next.Catalysts == nil {
		next.Catalysts = map[string]string{}
	}
	next.Catalysts[id] = source
	if !next.Valid() {
		return s, ErrInvalid
	}
	return next, nil
}

// Only the newly purchased level can bind a 佐合物. Omitting it is final.
func (s State) UpgradeWith(user string, stock economy.Inventory, level int, material, id string, at time.Time, rules Providers) (State, economy.Inventory, error) {
	next, left, err := s.Advance(stock, level, material, at)
	if err != nil {
		return s, stock, err
	}
	u := &next.History[level-1]
	if rules.Levels != nil {
		u.BaseEffect, err = rules.Levels.LevelEffect(user, level)
		if err != nil {
			return s, stock, err
		}
	}
	if id != "" {
		source, ok := s.Catalysts[id]
		if !ok || rules.Catalysts == nil {
			return s, stock, ErrInvalid
		}
		u.Special, err = rules.Catalysts.SpecialTechnology(user, level, id, source)
		if err != nil {
			return s, stock, err
		}
		u.CatalystID, u.Source = id, source
		delete(next.Catalysts, id)
		if len(next.Catalysts) == 0 {
			next.Catalysts = nil
		}
	}
	if !next.Valid() {
		return s, stock, ErrInvalid
	}
	return next, left, nil
}
