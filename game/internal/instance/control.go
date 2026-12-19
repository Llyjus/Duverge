package instance

import (
	"game/internal/character"
	"game/internal/fog"

	"game/internal/scheduler"
	"game/internal/tile"
	"math"
	"time"
)

const protectionTask = "game/protection"
const protectionDuration = time.Minute
const defaultCollisionWindow = 500 * time.Millisecond

// Unmodified sites have revision 1. Candidates is immutable and records
// who could have seen the vacancy just before the first assignment.
type siteControl struct {
	Revision                   uint64
	AssignedAt                 time.Time
	Candidates                 map[string]bool
	Battle, Challenger, Worker string
	ProtectedBy                string
	Until                      time.Time
}

func (i *GameInstance) controlAt(n int, now time.Time) (string, uint64, string, time.Time) {
	c := i.private.Controls[n]
	rev := max(1, c.Revision)
	owner := i.private.Events.Sites[n].OwnerID
	if c.Battle != "" {
		return "contested", rev, owner, time.Time{}
	}
	if now.Before(c.Until) {
		return "protected", rev, c.ProtectedBy, c.Until
	}
	// A direct read can race the scheduler at the exact expiration instant.
	if !c.Until.IsZero() {
		rev++
	}
	if owner != "" {
		return "controlled", rev, owner, time.Time{}
	}
	return "unclaimed", rev, "", time.Time{}
}

func (i *GameInstance) changeControl(n int, c siteControl) error {
	if c.Revision >= math.MaxUint64-1 {
		return ErrInvalidState
	}
	c.Revision = max(1, c.Revision) + 1
	if i.private.Controls == nil {
		i.private.Controls = map[int]siteControl{}
	}
	i.private.Controls[n] = c
	for u, k := range i.knowledge {
		if k.Fog.Knowledge(i.position(n)) != fog.Scouted {
			continue
		}
		if k.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		k.Revision++
		i.knowledge[u] = k
	}
	return nil
}

func (i *GameInstance) staffingChange(n int, at time.Time, allowRace bool) error {
	c := i.private.Controls[n]
	c.Candidates = nil
	c.AssignedAt = time.Time{}
	if allowRace && c.Until.IsZero() {
		c.Candidates = map[string]bool{}
		for u, k := range i.knowledge {
			if u != i.private.Events.Sites[n].OwnerID && k.Fog.Knowledge(i.position(n)) == fog.Scouted {
				c.Candidates[u] = true
			}
		}
		c.AssignedAt = at.UTC()
	}
	if err := i.changeControl(n, c); err != nil {
		return err
	}
	return i.contactOnWork(n, at)
}

func (i *GameInstance) contestCell(id string) (int, bool) {
	for n, c := range i.private.Controls {
		if c.Battle == id && id != "" {
			return n, true
		}
	}
	return 0, false
}

func (i *GameInstance) openContest(n int, user, id string, revision uint64, auto bool, now time.Time) error {
	c := i.private.Controls[n]
	w := i.private.Events.Sites[n]
	if w.OwnerID == "" || w.OwnerID == user || c.Battle != "" || now.Before(c.Until) || !i.siteWorking(w.OwnerID, n) || i.boundWorker(user, id) {
		return ErrInvalidState
	}
	if auto {
		window := i.private.CollisionWindow
		if window == 0 {
			window = defaultCollisionWindow
		}
		if c.Revision < 2 || revision == 0 || revision != c.Revision-1 || !c.Candidates[user] || now.Before(c.AssignedAt) || now.Sub(c.AssignedAt) > window {
			return ErrInvalidState
		}
	} else if revision != 0 && revision != max(1, c.Revision) {
		return ErrInvalidState
	}
	valid := false
	for _, ch := range i.gameplay[user].Roster() {
		if ch.ID == id && ch.Template.Profession == character.Production && ch.Status == character.Idle {
			valid = true
			break
		}
	}
	if !valid {
		return ErrInvalidState
	}
	bid, err := i.startBattleLocked("contest", user, w.OwnerID, DefaultBattleWindow, now)
	if err != nil {
		return err
	}
	if err = i.accrue(w.OwnerID, now); err != nil {
		return err
	}
	if err := i.contact(user, w.OwnerID, "contest", i.position(n), now); err != nil {
		return err
	}
	i.interruptProduction(w.OwnerID, n)
	return i.changeControl(n, siteControl{Revision: c.Revision, Battle: bid, Challenger: user, Worker: id})
}

// One shared scheduler entry wakes the match at the earliest protection
// deadline, including when a winner has recalled every worker.
func (i *GameInstance) scheduleProtection(now time.Time) error {
	var next time.Time
	for _, c := range i.private.Controls {
		if !c.Until.IsZero() && (next.IsZero() || c.Until.Before(next)) {
			next = c.Until
		}
	}
	if t, ok := i.tasks.Get(protectionTask); ok {
		if t.Due.Equal(next) {
			return nil
		}
		if err := i.tasks.Cancel(protectionTask); err != nil {
			return err
		}
	}
	if next.IsZero() {
		return nil
	}
	return i.tasks.Register(scheduler.Task{ID: protectionTask, Type: "protection", OwnerType: scheduler.Global, Interval: next.Sub(now)}, now)
}
func (i *GameInstance) expireProtection(at time.Time) error {
	for n, c := range i.private.Controls {
		if !c.Until.IsZero() && !at.Before(c.Until) {
			if err := i.changeControl(n, siteControl{Revision: c.Revision}); err != nil {
				return err
			}
		}
	}
	return i.scheduleProtection(at)
}

func (i *GameInstance) settleSite(n int, r BattleResult) error {
	c := i.private.Controls[n]
	w := i.private.Events.Sites[n]
	if w.OwnerID == "" || c.Battle != r.ID || r.Users != [2]string{c.Challenger, w.OwnerID} {
		return ErrInvalidState
	}
	next := siteControl{Revision: c.Revision}
	if r.Winner != w.OwnerID {
		s := i.gameplay[w.OwnerID]
		if err := s.SetStatus(w.CharacterID, character.Idle); err != nil {
			return err
		}
		i.gameplay[w.OwnerID] = s
		delete(i.private.Events.Sites, n)
		i.board.Tiles[n].Occupant = tile.Worker{}
	}
	if r.Winner != "" {
		u := r.Winner
		if u == c.Challenger {
			s := i.gameplay[u]
			if err := s.SetStatus(c.Worker, character.Working); err != nil {
				return err
			}
			i.gameplay[u] = s
			w = tile.Worker{OwnerID: u, CharacterID: c.Worker, Profession: character.Production}
			i.board.Tiles[n].Occupant = w
			i.private.Events.Sites[n] = w
		}
		// Freeze the existing clock's next boundary at settlement.
		// If this win starts the clock, the first cycle begins immediately.
		start := r.At
		if task, ok := i.tasks.Get(productionPrefix + u); ok {
			start = task.Due
		} else if err := i.startProduction(u, r.At); err != nil {
			return err
		}
		i.beginSite(u, n, r.At)
		next.ProtectedBy = u
		next.Until = start.Add(protectionDuration)
	}
	if err := i.changeControl(n, next); err != nil {
		return err
	}
	if err := i.contactOnWork(n, r.At); err != nil {
		return err
	}
	return i.scheduleProtection(r.At)
}

func (i *GameInstance) cancelSite(n int) error {
	c := i.private.Controls[n]
	if c.Battle == "" {
		return nil
	}
	if err := i.tasks.Cancel(battlePrefix + c.Battle); err != nil {
		return err
	}
	delete(i.private.Battles.Active, c.Battle)
	if err := i.changeControl(n, siteControl{Revision: c.Revision}); err != nil {
		return err
	}
	return i.contactOnWork(n, time.Now())
}

func (i *GameInstance) releaseControls(user string, now time.Time) error {
	for n, c := range i.private.Controls {
		if c.Battle != "" && (c.Challenger == user || i.private.Events.Sites[n].OwnerID == user) {
			if err := i.cancelSite(n); err != nil {
				return err
			}
		}
		if c.ProtectedBy == user {
			if err := i.changeControl(n, siteControl{Revision: c.Revision}); err != nil {
				return err
			}
		}
	}
	return i.scheduleProtection(now)
}

func (i *GameInstance) SetCollisionWindow(window time.Duration) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if window <= 0 || !i.acceptsInput() {
		return ErrInvalidState
	}
	prev := i.private.CollisionWindow
	i.private.CollisionWindow = window
	if err := i.persistLocked(); err != nil {
		i.private.CollisionWindow = prev
		return err
	}
	return nil
}

func (i *GameInstance) reservedProducer(id string) bool {
	for _, c := range i.private.Controls {
		if c.Battle != "" && c.Worker == id {
			return true
		}
	}
	return false
}
