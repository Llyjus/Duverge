package instance

import (
	"context"
	"time"
)

// NewTimedManager starts one event loop for each registered room match.
// Unassociated instances remain under explicit lifecycle control.
func NewTimedManager(duration time.Duration, finish func(context.Context, string) error) *Manager {
	m := NewManager()
	m.duration = duration
	m.finish = finish
	return m
}

func (i *GameInstance) endsAtMillis() int64 {
	if i.deadline.IsZero() {
		return 0
	}
	return i.deadline.UnixMilli()
}

// The input boundary also checks the deadline in case scheduling delays the timer.
func (i *GameInstance) acceptsInput() bool {
	return i.state == StateRunning && (i.deadline.IsZero() || time.Now().Before(i.deadline))
}

// Moves are event driven. Sleep until the next deadline rather than polling
// every instance at a fixed frame rate when no simulation step is needed.
func (m *Manager) runMatch(i *GameInstance) {
	defer m.loops.Done()
	timer := time.NewTimer(time.Until(i.deadline))
	defer timer.Stop()
	backoff := 250 * time.Millisecond
	for {
		select {
		case <-i.ctx.Done():
			return
		case <-timer.C:
		}
		// Claim this exact instance before looking it up by ID. A compensating
		// STOP that won the race must never complete a replacement instance.
		if _, _, err := i.Complete(); err != nil || i.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(i.ctx, 8*time.Second)
		err := m.finish(ctx, i.id)
		cancel()
		if err == nil || i.ctx.Err() != nil {
			return
		}
		// Complete reuses the original event and timestamp while FINISHING.
		timer.Reset(backoff)
		backoff = min(2*backoff, 10*time.Second)
	}
}
