// Package eventqueue schedules economy events against a caller-supplied clock.
package eventqueue

import (
	"slices"
	"time"
)

type Kind string

const (
	Directed         Kind = "directed"
	Auction          Kind = "auction"
	DirectedDuration      = 10 * time.Second
	AuctionDuration       = 5 * time.Second
)

// Participants includes Owner and, for auctions, the entire live roster.
// A zero StartedAt denotes a waiting event.
type Event struct {
	ID, Owner           string
	Participants        []string
	Kind                Kind
	StartedAt, Deadline time.Time
}

// Queue keeps insertion order for deterministic tie breaking and checkpointing.
// Its zero value is usable. Treat Events as read-only outside restoration.
type Queue struct{ Events []Event }

func (e Event) clone() Event {
	e.Participants = slices.Clone(e.Participants)
	return e
}

func (q Queue) Clone() Queue {
	out := Queue{Events: slices.Clone(q.Events)}
	for i, e := range out.Events {
		out.Events[i] = e.clone()
	}
	return out
}

func (q Queue) Find(id string) (Event, bool) {
	for _, e := range q.Events {
		if e.ID == id {
			return e.clone(), true
		}
	}
	return Event{}, false
}

// Enqueue admits waiting events only. Advance assigns the actual start time.
func (q *Queue) Enqueue(e Event) bool {
	if !e.StartedAt.IsZero() || !e.Deadline.IsZero() {
		return false
	}
	if !q.canAdd(e) {
		return false
	}
	q.Events = append(q.Events, e.clone())
	return true
}

func (q Queue) canAdd(e Event) bool {
	if e.ID == "" || len(e.Participants) < 2 || (e.Kind != Directed && e.Kind != Auction) || (e.Kind == Directed && len(e.Participants) != 2) {
		return false
	}
	seen := make(map[string]bool, len(e.Participants))
	for _, p := range e.Participants {
		if p == "" || seen[p] {
			return false
		}
		seen[p] = true
	}
	if !seen[e.Owner] {
		return false
	}
	for _, other := range q.Events {
		if other.ID == e.ID {
			return false
		}
		if other.Owner == e.Owner && other.Kind == e.Kind && (e.Kind == Auction || seen[other.Participants[0]] && seen[other.Participants[1]]) {
			return false
		}
	}
	return true
}

func (q *Queue) Remove(id string) bool {
	for i, e := range q.Events {
		if e.ID == id {
			q.Events = slices.Delete(q.Events, i, i+1)
			return true
		}
	}
	return false
}

// DropParticipant cancels owned and directed events. Surviving auctions
// retain their position and deadline while they still have a potential bidder.
func (q *Queue) DropParticipant(user string) []Event {
	var cancelled []Event
	for i := range q.Events {
		e := &q.Events[i]
		j := slices.Index(e.Participants, user)
		if j < 0 {
			continue
		}
		if e.Kind == Auction && e.Owner != user && len(e.Participants) > 2 {
			e.Participants = slices.Delete(e.Participants, j, j+1)
		} else {
			cancelled = append(cancelled, *e)
			*e = Event{}
		}
	}
	q.Events = slices.DeleteFunc(q.Events, func(e Event) bool { return e.ID == "" })
	return cancelled
}

// Advance expires running events in insertion order, then starts eligible work.
// Every waiting event reserves its place for ALL its participants, even when
// blocked on just one of them. Running events always come before both passes.
func (q *Queue) Advance(now time.Time) []Event {
	if now.IsZero() {
		return nil
	}
	var expired []Event
	busy := map[string]bool{}
	q.Events = slices.DeleteFunc(q.Events, func(e Event) bool {
		if e.StartedAt.IsZero() {
			return false
		}
		if !now.Before(e.Deadline) {
			expired = append(expired, e)
			return true
		}
		for _, p := range e.Participants {
			busy[p] = true
		}
		return false
	})
	for _, kind := range []Kind{Auction, Directed} {
		for i := range q.Events {
			e := &q.Events[i]
			if e.Kind != kind || !e.StartedAt.IsZero() {
				continue
			}
			blocked := false
			for _, p := range e.Participants {
				blocked = blocked || busy[p]
				busy[p] = true
			}
			if !blocked {
				e.StartedAt = now
				duration := DirectedDuration
				if kind == Auction {
					duration = AuctionDuration
				}
				e.Deadline = now.Add(duration)
			}
		}
	}
	return expired
}

// ResetAuction is called only after the caller has accepted a bid.
func (q *Queue) ResetAuction(id string, now time.Time) bool {
	for i := range q.Events {
		e := &q.Events[i]
		if e.ID == id && e.Kind == Auction && !e.StartedAt.IsZero() && now.Before(e.Deadline) && !now.Before(e.Deadline.Add(-AuctionDuration)) {
			e.Deadline = now.Add(AuctionDuration)
			return true
		}
	}
	return false
}

// Valid checks checkpoint structure and exclusive use of running participants.
// The caller owns live-roster validation.
func (q Queue) Valid() bool {
	busy := map[string]bool{}
	for i, e := range q.Events {
		if !(Queue{Events: q.Events[:i]}).canAdd(e) {
			return false
		}
		if e.StartedAt.IsZero() {
			if !e.Deadline.IsZero() {
				return false
			}
			continue
		}
		if e.Deadline.IsZero() || e.Kind == Directed && !e.Deadline.Equal(e.StartedAt.Add(DirectedDuration)) || e.Kind == Auction && e.Deadline.Before(e.StartedAt.Add(AuctionDuration)) {
			return false
		}
		for _, p := range e.Participants {
			if busy[p] {
				return false
			}
			busy[p] = true
		}
	}
	return true
}
