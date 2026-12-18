// Package survival tracks a player's permanent water source and shortages.
// The match owns roster, fog and scheduler changes.
package survival

import (
	"errors"
	"game/internal/tile"
	"time"
)

const GracePeriod = 180 * time.Second

type Mask uint8

const (
	WaterShortage Mask = 1 << iota
	FoodShortage
)

var ErrInvalid = errors.New("invalid survival state or assignment")

// State is a server-side checkpoint. Source is absolute and WorkerID includes its owner.
type State struct {
	Found       bool
	Source      tile.Position
	WorkerID    string
	Interrupted bool
	Deadline    time.Time
	Shortages   Mask
}

func New(start time.Time) State { return State{Deadline: start.Add(GracePeriod)} }

func (s State) Supplying() bool { return s.WorkerID != "" && !s.Interrupted }

func (s State) Validate() error {
	if s.Shortages & ^(WaterShortage|FoodShortage) != 0 || s.Source.X < 0 || s.Source.Y < 0 ||
		!s.Found && (s.Source != (tile.Position{}) || s.Interrupted || s.WorkerID != "") ||
		s.WorkerID != "" && !validID(s.WorkerID) {
		return ErrInvalid
	}
	// Exactly one of active supply, a grace period or a water shortage.
	thirsty := s.Shortages&WaterShortage != 0
	if s.Supplying() && thirsty || s.Deadline.IsZero() != (s.Supplying() || thirsty) {
		return ErrInvalid
	}
	if !s.Deadline.IsZero() && (s.Deadline.Year() < 1 || s.Deadline.Year() > 9999) {
		return ErrInvalid
	}
	return nil
}

// Scout is called only after actual scouting of a freshwater tile.
func (s *State) Scout(p tile.Position) bool {
	if !s.Found {
		s.Found = true
		s.Source = p
		return true
	}
	if p != s.Source || !s.Interrupted {
		return false
	}
	s.Interrupted = false
	if s.Supplying() {
		s.resume()
	}
	return true
}

// Hide affects the source itself, independently of traversal or nearby cells.
func (s *State) Hide(p tile.Position, now time.Time) bool {
	if !s.Found || p != s.Source || s.Interrupted {
		return false
	}
	if s.Supplying() {
		s.Deadline = now.Add(GracePeriod)
	}
	s.Interrupted = true
	return true
}

func (s *State) Assign(fullID string) error {
	if !s.Found || s.Interrupted || s.WorkerID != "" || !validID(fullID) {
		return ErrInvalid
	}
	s.WorkerID = fullID
	s.resume()
	return nil
}

func (s *State) resume() {
	s.Deadline = time.Time{}
	s.Shortages &^= WaterShortage
}

func (s *State) Expire(now time.Time) bool {
	if s.Deadline.IsZero() || now.Before(s.Deadline) {
		return false
	}
	s.Deadline = time.Time{}
	s.Shortages |= WaterShortage
	return true
}

func (s State) Name() string {
	switch {
	case s.Shortages&WaterShortage != 0:
		return "dehydrated"
	case !s.Found:
		return "searching"
	case s.Interrupted:
		return "interrupted"
	case !s.Supplying():
		return "awaiting_worker"
	default:
		return "supplying"
	}
}

type Permissions struct {
	Attack  bool `json:"attack"`
	Defense bool `json:"defense"`
	Contest bool `json:"contest"`
}

func (s State) Permissions() Permissions {
	enabled := s.Shortages == 0
	return Permissions{Attack: enabled, Defense: enabled, Contest: enabled}
}
