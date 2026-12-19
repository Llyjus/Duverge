package event

import "time"

// PendingEvent is server state. IDs are opaque and unique within a match.
// Deadlines use elapsed match time so pauses and restores preserve timing.
type PendingEvent struct {
	DefinitionID string
	ID           uint64
	Due          time.Duration
	Visibility   Visibility
	Recipient    string
}

// LifecycleCheckpoint belongs to the match loop. Retain terminal IDs until
// match end so a retried timer or claim cannot apply an outcome twice.
type LifecycleCheckpoint struct {
	NextDraw      uint64
	Pending       map[uint64]PendingEvent
	Resolved      map[uint64]bool
	Claimed       map[uint64]bool
	CooldownUntil map[string]time.Duration
}

func (c *LifecycleCheckpoint) Add(e PendingEvent) bool {
	if !e.valid() || c.Resolved[e.ID] || c.Claimed[e.ID] {
		return false
	}
	if _, exists := c.Pending[e.ID]; exists {
		return false
	}
	if c.Pending == nil {
		c.Pending = make(map[uint64]PendingEvent)
	}
	c.Pending[e.ID] = e
	return true
}

func (e PendingEvent) valid() bool {
	if e.ID == 0 || e.Due < 0 || !validEventID(e.DefinitionID) {
		return false
	}
	return e.Visibility == Global && e.Recipient == "" ||
		e.Visibility == Private && validEventID(e.Recipient)
}

// Finish records one terminal outcome. Only the successful caller may
// apply its effects. The match loop validates eligibility before calling.
func (c *LifecycleCheckpoint) Finish(id uint64, claimed bool) bool {
	if e, ok := c.Pending[id]; !ok || e.ID != id || !e.valid() || c.Resolved[id] || c.Claimed[id] {
		return false
	}
	terminal := &c.Resolved
	if claimed {
		terminal = &c.Claimed
	}
	if *terminal == nil {
		*terminal = make(map[uint64]bool)
	}
	(*terminal)[id] = true
	delete(c.Pending, id)
	return true
}

// EventNotice is the complete client payload. Routing stays server-side.
type EventNotice struct {
	ID uint64 `json:"id"`
}

func (c LifecycleCheckpoint) Project(id uint64, viewer string) (EventNotice, bool) {
	e, ok := c.Pending[id]
	if !ok || id == 0 || e.ID != id || c.Resolved[id] || c.Claimed[id] ||
		viewer == "" || !e.valid() || (e.Visibility == Private && viewer != e.Recipient) {
		return EventNotice{}, false
	}
	return EventNotice{ID: id}, true
}

type TimerScheduler interface {
	ScheduleEvent(id uint64, due time.Duration) error
}

type NoticeDelivery interface {
	DeliverEvent(viewer string, notice EventNotice) error
}

// Valid rejects inconsistent snapshots before a caller restores timer tasks.
func (c LifecycleCheckpoint) Valid() bool {
	for id, e := range c.Pending {
		if id != e.ID || !e.valid() || c.Resolved[id] || c.Claimed[id] {
			return false
		}
	}
	for id, done := range c.Resolved {
		if !done || id == 0 || c.Claimed[id] {
			return false
		}
	}
	for id, done := range c.Claimed {
		if !done || id == 0 {
			return false
		}
	}
	for key, due := range c.CooldownUntil {
		if key == "" || due < 0 {
			return false
		}
	}
	return true
}
