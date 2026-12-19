package instance

import (
	"crypto/rand"
	"encoding/binary"
	"game/internal/character"
	"math"
	"time"

	"game/internal/exploration"
	"game/internal/player"
	"game/internal/scheduler"
)

const explorationPrefix = "game/exploration/"

func (i *GameInstance) explorers(user string) int {
	return i.gameplay[user].Attributes().Population.Exploration
}

// Each player's first admission starts one personal clock. No progress
// accrues while waiting in the room or before a roster has been locked.
func (i *GameInstance) initExploration(user string, now time.Time) error {
	var seed [8]byte
	rand.Read(seed[:])
	s := exploration.New(binary.LittleEndian.Uint64(seed[:]))
	d := s.Duration(i.explorers(user))
	if d == 0 {
		d = 10 * time.Second
	} // legacy save with no explorers, frozen at 0%
	t := scheduler.Task{ID: explorationPrefix + user, Type: "exploration", OwnerType: scheduler.Player, OwnerID: user, Recurring: true, Interval: d}
	if err := i.tasks.Register(t, now); err != nil {
		return err
	}
	i.private.Exploration[user] = s
	return i.syncExploration(user, now)
}

// Only the clock rate depends on population. Target changes leave Due alone.
func (i *GameInstance) syncExploration(user string, now time.Time) error {
	current, ok := i.private.Exploration[user]
	if !ok {
		return nil
	}
	s := current.Clone()
	has := s.Ensure(i.board, i.knowledge[user].Fog)
	i.private.Exploration[user] = s
	id := explorationPrefix + user
	t, ok := i.tasks.Get(id)
	if !ok {
		return ErrInvalidState
	}
	d := s.Duration(i.explorers(user))
	if d > 0 && d != t.Interval {
		if err := i.tasks.UpdateInterval(id, d, now); err != nil {
			return err
		}
	}
	pause := !has || d == 0
	if pause == t.Paused {
		return nil
	}
	if pause {
		return i.tasks.Pause(id, now)
	}
	return i.tasks.Resume(id, now)
}

// Called after the scheduler advances exactly one cycle. Use its original
// due time, including on recovery, so delayed wakeups never move the phase.
func (i *GameInstance) finishExploration(user string, due time.Time) error {
	current, ok := i.private.Exploration[user]
	known := i.knowledge[user]
	if !ok || known.Revision == math.MaxUint64 {
		return ErrInvalidState
	}
	s := current.Clone()
	known.Fog = known.Fog.Clone()
	p, err := s.Complete(i.board, known.Fog)
	if err != nil {
		return err
	}
	known.Revision++
	i.knowledge[user] = known
	i.private.Exploration[user] = s
	if s.Target == nil {
		if err := i.tasks.Pause(explorationPrefix+user, due); err != nil {
			return err
		}
	}
	if err := i.setProducer(user, p, character.Working, due); err != nil {
		return err
	}
	if score := i.score(user); score != nil {
		score.Scouts++
	}
	if err := i.contactOnScout(user, p, due); err != nil {
		return err
	}
	return i.scoutWater(user, p, due)
}

// An action arriving at a deadline cannot redirect the already-earned tile.
// Catch-up is bounded by the number of unscouted cells on this board.
func (i *GameInstance) settleExploration(user string, now time.Time) error {
	id := explorationPrefix + user
	for {
		t, ok := i.tasks.Get(id)
		if !ok || t.Paused || t.Due.After(now) {
			return nil
		}
		if err := i.tasks.Advance(id, t.Due); err != nil {
			return err
		}
		if err := i.finishExploration(user, t.Due); err != nil {
			return err
		}
	}
}

func (i *GameInstance) Explore(gateway, user string, seq uint64, data []byte) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	err := i.transact(user, time.Now(), func(now time.Time) error {
		s := i.private.Exploration[user].Clone()
		if err := s.Apply(i.board, i.knowledge[user].Fog, data); err != nil {
			return err
		}
		i.private.Exploration[user] = s
		if err := i.syncExploration(user, now); err != nil {
			return err
		}
		route.Sequence = seq
		i.players[user] = route
		i.revision++
		return nil
	})
	if err != nil {
		return Update{}, err
	}
	return i.snapshotPlayers(), nil
}

func (i *GameInstance) AddExplorationModifier(user, source string, percent int) error {
	if source == exploration.FamineSource {
		return ErrInvalidState
	}
	return i.privateEdit(user, func(now time.Time) error {
		s := i.private.Exploration[user].Clone()
		if err := s.SetMultiplier(source, percent); err != nil {
			return err
		}
		i.private.Exploration[user] = s
		return i.syncExploration(user, now)
	})
}

func (i *GameInstance) RemoveExplorationModifier(user, source string) error {
	if source == exploration.FamineSource {
		return ErrInvalidState
	}
	return i.privateEdit(user, func(now time.Time) error {
		s := i.private.Exploration[user].Clone()
		if _, ok := s.Multipliers[source]; !ok {
			return ErrInvalidState
		}
		s.RemoveMultiplier(source)
		i.private.Exploration[user] = s
		return i.syncExploration(user, now)
	})
}

func (i *GameInstance) GetExplorationProgress(user string) (float64, error) {
	return i.GetProgress(explorationPrefix + user)
}

func (i *GameInstance) restoreExploration(now time.Time, expected map[string]bool) error {
	legacy := i.private.Exploration == nil
	if legacy {
		i.private.Exploration = make(map[string]exploration.State)
	}
	count := 0
	for user, state := range i.gameplay {
		if state.Status() != player.Active {
			continue
		}
		count++
		if legacy {
			if err := i.initExploration(user, now); err != nil {
				return err
			}
		}
		s, ok := i.private.Exploration[user]
		if !ok || s.Validate(i.board, i.knowledge[user].Fog) != nil {
			return ErrInvalidState
		}
		id := explorationPrefix + user
		t, ok := i.tasks.Get(id)
		d := s.Duration(i.explorers(user))
		if !ok || t.Type != "exploration" || t.OwnerType != scheduler.Player || t.OwnerID != user || !t.Recurring || t.Cycle != t.Interval || (d > 0 && t.Interval != d) || t.Paused != (s.Target == nil || d == 0) {
			return ErrInvalidState
		}
		expected[id] = true
	}
	if count != len(i.private.Exploration) {
		return ErrInvalidState
	}
	return nil
}

func (i *GameInstance) GetExplorationEfficiency(user string) (float64, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	s, ok := i.private.Exploration[user]
	if !ok {
		return 0, ErrInvalidState
	}
	return s.Efficiency(), nil
}

func (i *GameInstance) GetExplorationInterval(user string) (time.Duration, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	s, ok := i.private.Exploration[user]
	if !ok {
		return 0, ErrInvalidState
	}
	return s.Duration(i.explorers(user)), nil
}
