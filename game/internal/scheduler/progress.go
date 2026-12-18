package scheduler

import (
	"container/heap"
	"math/bits"
	"time"
)

func (e *entry) remaining(now time.Time) time.Duration {
	if e.Paused {
		return e.Remaining
	}
	return min(e.Cycle, max(0, e.Due.Sub(now)))
}
func (s *Scheduler) GetProgress(id string, now time.Time) (float64, error) {
	e := s.byID[id]
	if e == nil {
		return 0, ErrMissing
	}
	if !validTime(now) {
		return 0, ErrInvalid
	}
	return float64(e.Cycle-e.remaining(now)) / float64(e.Cycle), nil
}

// A due event must be consumed before editing its next cycle.
func (s *Scheduler) editable(id string, now time.Time) (*entry, error) {
	e := s.byID[id]
	if e == nil {
		return nil, ErrMissing
	}
	if !validTime(now) {
		return nil, ErrInvalid
	}
	if !e.Paused && !now.Before(e.Due) {
		return nil, ErrDue
	}
	return e, nil
}
func (s *Scheduler) Pause(id string, now time.Time) error {
	e, err := s.editable(id, now)
	if err != nil {
		return err
	}
	if e.Paused {
		return ErrPaused
	}
	heap.Remove(&s.active, e.index)
	e.Remaining = e.remaining(now)
	e.Due = time.Time{}
	e.Paused = true
	return nil
}
func (s *Scheduler) Resume(id string, now time.Time) error {
	e, err := s.editable(id, now)
	if err != nil {
		return err
	}
	if !e.Paused {
		return ErrPaused
	}
	due := now.UTC().Add(e.Remaining)
	if !validTime(due) {
		return ErrInvalid
	}
	e.Due = due
	e.Remaining = 0
	e.Paused = false
	heap.Push(&s.active, e)
	return nil
}
func (s *Scheduler) UpdateInterval(id string, interval time.Duration, now time.Time) error {
	e, err := s.editable(id, now)
	if err != nil {
		return err
	}
	if interval <= 0 || !e.Recurring {
		return ErrInvalid
	}
	// Round up to a nanosecond without overflowing duration multiplication.
	hi, lo := bits.Mul64(uint64(e.remaining(now)), uint64(interval))
	q, r := bits.Div64(hi, lo, uint64(e.Cycle))
	if r != 0 {
		q++
	}
	if e.Paused {
		e.Remaining = time.Duration(q)
	} else {
		due := now.UTC().Add(time.Duration(q))
		if !validTime(due) {
			return ErrInvalid
		}
		e.Due = due
		heap.Fix(&s.active, e.index)
	}
	e.Interval, e.Cycle = interval, interval
	return nil
}

// Reschedule resets a one-shot delay or the next recurring deadline.
func (s *Scheduler) Reschedule(id string, due, now time.Time) error {
	e, err := s.editable(id, now)
	if err != nil {
		return err
	}
	if e.Paused {
		return ErrPaused
	}
	due = due.UTC()
	if !validTime(due) || !due.After(now) || !now.Add(due.Sub(now)).Equal(due) {
		return ErrInvalid
	}
	e.Cycle = due.Sub(now)
	e.Due = due
	heap.Fix(&s.active, e.index)
	return nil
}
