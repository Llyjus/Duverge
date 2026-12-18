package scheduler

import (
	"bytes"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalid   = errors.New("invalid scheduled task or time")
	ErrDuplicate = errors.New("duplicate task ID")
	ErrMissing   = errors.New("task not found")
	ErrDue       = errors.New("task already due")
	ErrPaused    = errors.New("invalid pause state")
)

// Task is a value copy. Register starts the first interval at now.
// A non-recurring task uses Interval as its initial delay.
type Task struct {
	ID, Type                      string
	Payload                       []byte
	OwnerType                     OwnerType
	OwnerID                       string
	Interval, BaseInterval, Cycle time.Duration
	Recurring                     bool
	Due                           time.Time
	Paused                        bool
	Remaining                     time.Duration
}

func (t Task) copy() Task { t.Payload = bytes.Clone(t.Payload); return t }
func valid(s string) bool { return utf8.ValidString(s) && strings.TrimSpace(s) != "" }
func (t Task) valid() bool {
	if !valid(t.ID) || !valid(t.Type) || !t.owner().valid() || t.Interval <= 0 || t.BaseInterval <= 0 || t.Cycle <= 0 {
		return false
	}
	if t.Paused {
		return t.Due.IsZero() && t.Remaining > 0 && t.Remaining <= t.Cycle
	}
	return validTime(t.Due) && t.Remaining == 0
}
func validTime(t time.Time) bool { return !t.IsZero() && t.Year() >= 1 && t.Year() <= 9999 }
