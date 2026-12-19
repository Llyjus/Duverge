// Package team freezes Room's ordered roster before any gameplay command.
package team

import (
	"errors"
	"strings"
	"unicode/utf8"
)

type Lineup struct {
	Mode  string
	Users [4]string
}

func New(mode string, users []string) (Lineup, error) {
	if mode == "" && len(users) == 0 {
		return Lineup{}, nil
	}
	var l Lineup
	l.Mode = mode
	copy(l.Users[:], users)
	if len(users) != l.Len() || mode == "" || !l.Valid() {
		return Lineup{}, errors.New("invalid match lineup")
	}
	return l, nil
}

// Len excludes trailing unused seats in the fixed-size checkpoint.
func (l Lineup) Len() int {
	n := len(l.Users)
	for n > 0 && l.Users[n-1] == "" {
		n--
	}
	return n
}

func (l Lineup) Valid() bool {
	if l.Mode == "" {
		return l == Lineup{}
	}
	n := l.Len()
	if !(l.Mode == "solo" && n >= 2 || l.Mode == "duo" && n == 4) {
		return false
	}
	seen := map[string]bool{}
	for _, u := range l.Users[:l.Len()] {
		if strings.TrimSpace(u) == "" || len(u) > 128 || !utf8.ValidString(u) || seen[u] {
			return false
		}
		seen[u] = true
	}
	return true
}
func (l Lineup) Team(u string) int {
	if l.Mode == "" {
		return 0
	}
	for j, v := range l.Users[:l.Len()] {
		if v == u {
			if l.Mode == "duo" {
				return j/2 + 1
			}
			return j + 1
		}
	}
	return 0
}
func (l Lineup) Partner(u string) string {
	if l.Mode == "duo" {
		for j, v := range l.Users[:l.Len()] {
			if v == u {
				return l.Users[j^1]
			}
		}
	}
	return ""
}

// Winner returns zero until a single team holds every surviving base.
func (l Lineup) Winner(eliminated []string) int {
	gone := map[string]bool{}
	for _, u := range eliminated {
		if gone[u] || l.Team(u) == 0 {
			return 0
		}
		gone[u] = true
	}
	winner := 0
	for _, u := range l.Users[:l.Len()] {
		if gone[u] {
			continue
		}
		t := l.Team(u)
		if winner != 0 && winner != t {
			return 0
		}
		winner = t
	}
	return winner
}
