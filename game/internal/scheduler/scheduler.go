// Package scheduler keeps a single match timeline. The caller serializes access.
package scheduler

import (
	"container/heap"
	"time"
)

type Scheduler struct {
	active queue
	byID   map[string]*entry
	owners map[owner]map[string]*entry
}

func New() *Scheduler {
	return &Scheduler{byID: make(map[string]*entry), owners: make(map[owner]map[string]*entry)}
}

func (s *Scheduler) Register(t Task, now time.Time) error {
	if !validTime(now) || !t.Due.IsZero() || t.Paused || t.Remaining != 0 {
		return ErrInvalid
	}
	t.BaseInterval, t.Cycle = t.Interval, t.Interval
	t.Due = now.UTC().Add(t.Interval)
	return s.insert(t)
}
func (s *Scheduler) insert(t Task) error {
	if !t.valid() {
		return ErrInvalid
	}
	if s.byID[t.ID] != nil {
		return ErrDuplicate
	}
	e := &entry{Task: t.copy(), index: -1}
	s.byID[t.ID] = e
	o := t.owner()
	if s.owners[o] == nil {
		s.owners[o] = make(map[string]*entry)
	}
	s.owners[o][t.ID] = e
	if !t.Paused {
		heap.Push(&s.active, e)
	}
	return nil
}
func (s *Scheduler) Get(id string) (Task, bool) {
	e := s.byID[id]
	if e == nil {
		return Task{}, false
	}
	return e.Task.copy(), true
}
func (s *Scheduler) Cancel(id string) error {
	e := s.byID[id]
	if e == nil {
		return ErrMissing
	}
	if e.index >= 0 {
		heap.Remove(&s.active, e.index)
	}
	delete(s.byID, id)
	o := e.owner()
	delete(s.owners[o], id)
	if len(s.owners[o]) == 0 {
		delete(s.owners, o)
	}
	return nil
}
func (s *Scheduler) NextDeadline() (time.Time, bool) {
	if len(s.active) == 0 {
		return time.Time{}, false
	}
	return s.active[0].Due, true
}

// PopDue advances by scheduled time, interleaving overdue cycles in heap order.
func (s *Scheduler) PopDue(now time.Time, limit int) []Task {
	var out []Task
	for len(out) < limit && len(s.active) > 0 {
		e := s.active[0]
		if now.Before(e.Due) {
			break
		}
		out = append(out, e.Task.copy())
		if next := e.Due.Add(e.Interval); e.Recurring && validTime(next) {
			e.Cycle = e.Interval
			e.Due = next
			heap.Fix(&s.active, 0)
		} else {
			s.Cancel(e.ID)
		}
	}
	return out
}

// Advance coalesces due cycles for recurring counters with no intermediate
// side effects. Keep the original phase even after a long pause in delivery.
func (s *Scheduler) Advance(id string, now time.Time) error {
	e := s.byID[id]
	if e == nil || !e.Recurring || e.Paused || !validTime(now) || now.Before(e.Due) {
		return ErrInvalid
	}
	due := now.UTC().Add(e.Interval - now.Sub(e.Due)%e.Interval)
	if !validTime(due) {
		return ErrInvalid
	}
	e.Due = due
	e.Cycle = e.Interval
	heap.Fix(&s.active, e.index)
	return nil
}
