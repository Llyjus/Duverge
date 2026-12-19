package instance

import (
	"maps"
	"math"
	"time"

	"game/internal/character"

	"game/internal/exploration"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/survival"
	"game/internal/tile"
)

// Equal timestamps are ordered exploration, recruitment, then water expiry.
const waterPrefix = "game/water/"

type life struct {
	survival.State
	RecruitmentHeld bool
}

func (i *GameInstance) Survival(user string) (survival.State, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	l, ok := i.private.Life[user]
	return l.State, ok
}

func (i *GameInstance) waterStart(now time.Time) time.Time {
	if i.createdAt.IsZero() {
		return now
	}
	return i.createdAt
}

func (i *GameInstance) initLife(user string, now time.Time) error {
	l := life{State: survival.New(i.waterStart(now))}
	if err := i.changeLife(user, l, now); err != nil {
		return err
	}
	return i.syncFood(user, i.waterStart(now))
}

func (i *GameInstance) syncFood(user string, now time.Time) error {
	l := i.private.Life[user]
	debt := i.private.Wallets[user].FoodDebt
	if debt > 0 {
		l.Shortages |= survival.FoodShortage
	} else {
		l.Shortages &^= survival.FoodShortage
	}
	if l == i.private.Life[user] {
		return nil
	}
	return i.changeLife(user, l, now)
}

// Only transitions into/out of the union of shortage reasons affect clocks.
// A separate pause requested by trusted game logic survives famine recovery.
func (i *GameInstance) changeLife(user string, next life, at time.Time) error {
	old := i.private.Life[user]
	if !old.Deadline.Equal(next.Deadline) {
		id := waterPrefix + user
		_ = i.tasks.Cancel(id)
		if !next.Deadline.IsZero() {
			t := scheduler.Task{ID: id, Type: "water", OwnerType: scheduler.Player, OwnerID: user, Interval: survival.GracePeriod}
			if err := i.tasks.Register(t, next.Deadline.Add(-survival.GracePeriod)); err != nil {
				return err
			}
		}
	}
	if next.WorkerID != "" && (old.WorkerID == "" || old.Interrupted != next.Interrupted) {
		status := character.Working
		if next.Interrupted {
			status = character.Trapped
		}
		p := i.gameplay[user]
		if err := p.SetStatus(next.WorkerID, status); err != nil {
			return err
		}
		i.gameplay[user] = p
	}
	i.private.Life[user] = next
	hungry := next.Shortages != 0
	if (old.RecruitmentHeld || old.Shortages != 0) != (next.RecruitmentHeld || hungry) {
		id := incomePrefix + user
		if next.RecruitmentHeld || hungry {
			// Debt at the exact recruitment deadline forfeits this tick.
			if t, ok := i.tasks.Get(id); ok && t.Due.Equal(at) {
				if err := i.tasks.Advance(id, at); err != nil {
					return err
				}
			}
			if err := i.tasks.Pause(id, at); err != nil {
				return err
			}
		} else if err := i.tasks.Resume(id, at); err != nil {
			return err
		}
	}
	if (old.Shortages != 0) != hungry {
		if score := i.score(user); score != nil {
			if hungry {
				score.HungryAt = at
			} else {
				score.endFamine(at)
			}
		}
		s := i.private.Exploration[user].Clone()
		if hungry {
			if err := i.withdrawBattles(user); err != nil {
				return err
			}
			if err := s.SetMultiplier(exploration.FamineSource, 50); err != nil {
				return err
			}
		} else {
			if err := i.cancelRecoveredAuction(user, at); err != nil {
				return err
			}
			s.RemoveMultiplier(exploration.FamineSource)
		}
		i.private.Exploration[user] = s
		if t, ok := i.tasks.Get(explorationPrefix + user); ok && !t.Paused && t.Due.Add(-t.Cycle).After(at) {
			at = t.Due.Add(-t.Cycle)
		}
		return i.syncExploration(user, at)
	}
	return nil
}

func (i *GameInstance) holdRecruitment(user string, hold bool) error {
	return i.privateEdit(user, func(now time.Time) error {
		l := i.private.Life[user]
		if l.RecruitmentHeld == hold {
			return scheduler.ErrPaused
		}
		l.RecruitmentHeld = hold
		return i.changeLife(user, l, now)
	})
}

func (i *GameInstance) scoutWater(user string, p tile.Position, at time.Time) error {
	t, ok := i.board.At(p)
	if !ok || !t.IsFreshWater() {
		return nil
	}
	l := i.private.Life[user]
	if !l.Scout(p) {
		return nil
	}
	return i.changeLife(user, l, at)
}

func (i *GameInstance) expireWater(user string, at time.Time) error {
	l := i.private.Life[user]
	if !l.Expire(at) {
		return ErrInvalidState
	}
	return i.changeLife(user, l, at)
}

// Never credit a late command across a pending shortage. Catch up to the
// boundary first. Scouting the original source may cancel the deadline.
func (i *GameInstance) settleLife(user string, now time.Time) error {
	if i.gameplay[user].Status() != player.Active {
		return nil
	}
	if d := i.private.Life[user].Deadline; !d.IsZero() && !d.After(now) {
		if err := i.settleExploration(user, d); err != nil {
			return err
		}
		if err := i.settle(user, d); err != nil {
			return err
		}
		if i.private.Life[user].Deadline.Equal(d) {
			if err := i.expireWater(user, d); err != nil {
				return err
			}
		}
	}
	if err := i.settleExploration(user, now); err != nil {
		return err
	}
	return i.settle(user, now)
}

func (i *GameInstance) AssignWater(gateway, user string, seq uint64, data []byte) (Update, error) {
	id, err := survival.ParseAssignWater(data, user)
	if err != nil {
		return Update{}, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	workers := maps.Clone(i.board.WaterWorkers)
	err = i.transact(user, time.Now(), func(now time.Time) error {
		l := i.private.Life[user]
		if i.reservedProducer(id) || !l.Found || !i.knowledge[user].Fog.CanUse(i.board, l.Source) {
			return ErrInvalidState
		}
		if err := l.Assign(id); err != nil {
			return err
		}
		for _, c := range i.gameplay[user].Roster() {
			if c.ID != id {
				continue
			}
			if err := i.board.Assign(l.Source, c); err != nil {
				return err
			}
			if err := i.changeLife(user, l, now); err != nil {
				return err
			}
			route.Sequence = seq
			i.players[user] = route
			i.revision++
			return nil
		}
		return ErrInvalidState
	})
	if err != nil {
		i.board.WaterWorkers = workers
		return Update{}, err
	}
	return i.snapshotPlayers(), nil
}

// Legacy saves did not record scouting order. Use the first currently
// scouted fresh tile in row-major order, never a historical report.
func (i *GameInstance) legacyLife(user string, now time.Time) error {
	income, _ := i.tasks.Get(incomePrefix + user)
	l := life{State: survival.New(i.waterStart(now)), RecruitmentHeld: income.Paused}
	for n, t := range i.board.Tiles {
		p := tile.Position{X: n % i.board.Config.Width, Y: n / i.board.Config.Width}
		if t.IsFreshWater() && i.knowledge[user].Fog.Knowledge(p) == fog.Scouted {
			l.Scout(p)
			break
		}
	}
	i.private.Life[user] = life{RecruitmentHeld: income.Paused}
	if err := i.changeLife(user, l, now); err != nil {
		return err
	}
	return i.syncFood(user, i.waterStart(now))
}

func (i *GameInstance) restoreLife(now time.Time, expected map[string]bool, oldFood bool) error {
	legacy := i.private.Life == nil
	if legacy {
		i.private.Life = make(map[string]life)
	}
	for user, p := range i.gameplay {
		if legacy {
			if p.Status() != player.Active {
				i.private.Life[user] = life{}
				continue
			}
			if err := i.legacyLife(user, now); err != nil {
				return err
			}
		}
		l, ok := i.private.Life[user]
		if !ok {
			return ErrInvalidState
		}
		if p.Status() != player.Active {
			continue
		}
		// Pre-debt saves treated an empty wallet as a shortage. Start the new
		// clock at recovery, without inventing arrears for past cycles.
		if oldFood && l.Shortages&survival.FoodShortage != 0 {
			at := now
			if t, ok := i.tasks.Get(explorationPrefix + user); ok && !t.Paused && !t.Due.After(now) {
				at = t.Due.Add(-time.Nanosecond)
			}
			if err := i.syncFood(user, at); err != nil {
				return err
			}
			l = i.private.Life[user]
		}
		if l.State.Validate() != nil {
			return ErrInvalidState
		}
		if l.Found {
			t, ok := i.board.At(l.Source)
			if !ok || !t.IsFreshWater() || l.Interrupted == (i.knowledge[user].Fog.Knowledge(l.Source) == fog.Scouted) {
				return ErrInvalidState
			}
		}
		if !l.Deadline.IsZero() {
			id := waterPrefix + user
			t, ok := i.tasks.Get(id)
			if !ok || t.Type != "water" || t.OwnerID != user || t.OwnerType != scheduler.Player || t.Recurring || t.Paused || !t.Due.Equal(l.Deadline) || t.Interval != survival.GracePeriod {
				return ErrInvalidState
			}
			expected[id] = true
		}
		debt := i.private.Wallets[user].FoodDebt
		income, _ := i.tasks.Get(incomePrefix + user)
		multiplier := i.private.Exploration[user].Multipliers[exploration.FamineSource]
		if (debt > 0) != (l.Shortages&survival.FoodShortage != 0) || income.Paused != (l.RecruitmentHeld || l.Shortages != 0) || (l.Shortages != 0 && multiplier != 50) || (l.Shortages == 0 && multiplier != 0) {
			return ErrInvalidState
		}
		found := false
		for _, c := range p.Roster() {
			if c.ID != l.WorkerID {
				if c.Status == character.Trapped && !i.boundWorker(user, c.ID) {
					return ErrInvalidState
				}
				continue
			}
			if (l.Interrupted && c.Status != character.Trapped) || (!l.Interrupted && c.Status != character.Working) {
				return ErrInvalidState
			}
			c.Status = character.Idle
			if err := i.board.Assign(l.Source, c); err != nil {
				return err
			}
			found = true
		}
		if (l.WorkerID != "") != found {
			return ErrInvalidState
		}
	}
	if len(i.private.Life) != len(i.gameplay) {
		return ErrInvalidState
	}
	return nil
}
