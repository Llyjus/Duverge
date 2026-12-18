package instance

import (
	"context"
	"errors"
	"log/slog"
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
	return i.lease.valid() && i.state == StateRunning && (i.deadline.IsZero() || time.Now().Before(i.deadline))
}

// Moves are event driven. Sleep until the next deadline rather than polling
// every instance at a fixed frame rate when no simulation step is needed.
func (m *Manager) runMatch(i *GameInstance, replayPending bool) {
	defer m.loops.Done()
	timer := time.NewTimer(0)
	defer timer.Stop()
	backoff := 250 * time.Millisecond
	wake := i.wake
	for {
		select {
		case <-i.ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
		next, complete, err := i.step(replayPending)
		if !complete && err == nil {
			if next.IsZero() {
				timer.Stop()
			} else {
				timer.Reset(time.Until(next))
			}
			wake = i.wake
			backoff = 250 * time.Millisecond
			continue
		}
		// A queued schedule edit must never bypass completion retry backoff.
		wake = nil
		// Claim this exact instance before looking it up by ID. A compensating
		// STOP that won the race must never complete a replacement instance.
		if err == nil {
			_, _, err = i.Complete()
		}
		if err != nil {
			if errors.Is(err, errSuperseded) {
				// The checkpoint was removed or replaced. Never retry a stale write
				// forever or delete the replacement. Room independently fences cleanup.
				m.mu.Lock()
				if m.instances[i.id] == i {
					delete(m.instances, i.id)
				}
				m.mu.Unlock()
				i.cancel()
				slog.Warn("discarding superseded match", "instance", i.id)
				return
			}
			if !complete {
				slog.Warn("retrying scheduled tasks", "instance", i.id, "error", err)
				delay := backoff
				if !i.deadline.IsZero() {
					delay = min(delay, time.Until(i.deadline))
				}
				timer.Reset(delay)
				backoff = min(2*backoff, 10*time.Second)
				wake = i.wake
				continue
			}
			if i.ctx.Err() != nil || i.GetState() != StateFinishing {
				return
			}
			timer.Reset(backoff)
			backoff = min(2*backoff, 10*time.Second)
			continue
		}
		if i.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(i.ctx, 8*time.Second)
		err = m.finish(ctx, i.id)
		cancel()
		if err == nil || i.ctx.Err() != nil {
			return
		}
		// Complete reuses the original event and timestamp while FINISHING.
		timer.Reset(backoff)
		backoff = min(2*backoff, 10*time.Second)
	}
}
