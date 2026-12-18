package instance

import (
	"game/internal/consumption"
	"game/internal/economy"
	"game/internal/player"
	"game/internal/scheduler"
	"maps"
	"slices"
	"time"
	"unicode/utf8"
)

// Task names break ties in the match heap: exploration, production,
// provisions, recruitment, resource resets, then water expiry.
const consumptionPrefix = "game/provisions/"
const defaultFoodInterval = 10 * time.Second

type upkeep struct {
	Base       int64
	Interval   time.Duration
	Last       time.Time
	Work       consumption.Ledger
	Characters map[string]int
	Modifiers  map[string]int
}

func (i *GameInstance) initConsumption(user string, at time.Time) error {
	s := upkeep{Base: 10, Interval: defaultFoodInterval, Last: at.UTC()}
	task := scheduler.Task{ID: consumptionPrefix + user, Type: "consumption", OwnerID: user, OwnerType: scheduler.Player, Recurring: true, Interval: s.Interval}
	if err := i.tasks.Register(task, at); err != nil {
		return err
	}
	i.private.Consumption[user] = s
	return nil
}

// The roster's population is cached. Only exceptional rates need a lookup.
func (s upkeep) add(l *consumption.Ledger, p player.State, d time.Duration) error {
	weight := int64(p.Attributes().Population.Total()) * 100
	for _, pct := range s.Characters {
		weight += int64(pct) - 100
	}
	return l.Add(s.Base, weight, d, s.Interval, slices.Collect(maps.Values(s.Modifiers))...)
}
func (i *GameInstance) accrueFood(user string, at time.Time) error {
	s, ok := i.private.Consumption[user]
	if !ok || s.Last.Equal(at) {
		return nil
	}
	d := at.Sub(s.Last)
	if d < 0 || d > s.Interval {
		return ErrInvalidState
	}
	if err := s.add(&s.Work, i.gameplay[user], d); err != nil {
		return err
	}
	s.Last = at.UTC()
	i.private.Consumption[user] = s
	return nil
}

func (w *Wallet) creditFood(amount int64) error {
	stock, debt, err := consumption.Credit(w.Resources[economy.Food-1], w.FoodDebt, amount)
	if err != nil {
		return err
	}
	w.Resources[economy.Food-1], w.FoodDebt = stock, debt
	return nil
}

func (i *GameInstance) consume(user string, due time.Time) error {
	if err := i.accrueFood(user, due); err != nil {
		return err
	}
	s := i.private.Consumption[user]
	cost, err := s.Work.Amount()
	if err != nil {
		return err
	}
	w := i.private.Wallets[user]
	stock, debt, err := consumption.Settle(w.Resources[economy.Food-1], w.FoodDebt, cost)
	if err != nil {
		return err
	}
	w.Resources[economy.Food-1], w.FoodDebt = stock, debt
	s.Work = consumption.Ledger{}
	i.private.Consumption[user] = s
	i.private.Wallets[user] = w
	return i.syncFood(user, due)
}

func (i *GameInstance) GetConsumptionInterval(user string) (time.Duration, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	s, ok := i.private.Consumption[user]
	return s.Interval, ok
}
func (i *GameInstance) GetConsumptionProgress(user string) (float64, error) {
	return i.GetProgress(consumptionPrefix + user)
}
func (i *GameInstance) editConsumption(user string, edit func(*upkeep, time.Time) error) error {
	return i.privateEdit(user, func(now time.Time) error {
		if err := i.accrueFood(user, now); err != nil {
			return err
		}
		s := i.private.Consumption[user]
		if err := edit(&s, now); err != nil {
			return err
		}
		var full consumption.Ledger
		if err := s.add(&full, i.gameplay[user], s.Interval); err != nil {
			return err
		}
		if _, err := full.Amount(); err != nil {
			return err
		}
		i.private.Consumption[user] = s
		return nil
	})
}
func (i *GameInstance) SetConsumptionInterval(user string, d time.Duration) error {
	if d < time.Millisecond {
		return ErrInvalidState
	}
	return i.editConsumption(user, func(s *upkeep, at time.Time) error {
		s.Interval = d
		return i.tasks.UpdateInterval(consumptionPrefix+user, d, at)
	})
}
func (i *GameInstance) SetBaseFoodConsumption(user string, amount int64) error {
	if amount < 0 {
		return ErrInvalidState
	}
	return i.editConsumption(user, func(s *upkeep, _ time.Time) error { s.Base = amount; return nil })
}
func hasCharacter(p player.State, id string) bool {
	for _, c := range p.Roster() {
		if c.ID == id {
			return true
		}
	}
	return false
}
func (i *GameInstance) SetCharacterConsumption(user, id string, pct int) error {
	return i.editConsumption(user, func(s *upkeep, _ time.Time) error {
		if pct < 0 || pct > 100000 || !hasCharacter(i.gameplay[user], id) {
			return ErrInvalidState
		}
		s.Characters = maps.Clone(s.Characters)
		if s.Characters == nil {
			s.Characters = map[string]int{}
		}
		if pct == 100 {
			delete(s.Characters, id)
		} else {
			s.Characters[id] = pct
		}
		return nil
	})
}
func (i *GameInstance) AddConsumptionModifier(user, source string, pct int) error {
	if pct < 0 || pct > 100000 || source == "" || !utf8.ValidString(source) {
		return ErrInvalidState
	}
	return i.editConsumption(user, func(s *upkeep, _ time.Time) error {
		s.Modifiers = maps.Clone(s.Modifiers)
		if s.Modifiers == nil {
			s.Modifiers = map[string]int{}
		}
		s.Modifiers[source] = pct
		return nil
	})
}
func (i *GameInstance) RemoveConsumptionModifier(user, source string) error {
	return i.editConsumption(user, func(s *upkeep, _ time.Time) error {
		if _, ok := s.Modifiers[source]; !ok {
			return ErrInvalidState
		}
		s.Modifiers = maps.Clone(s.Modifiers)
		delete(s.Modifiers, source)
		return nil
	})
}

func (i *GameInstance) restoreConsumption(now time.Time, expected map[string]bool) error {
	legacy := i.private.Consumption == nil
	if legacy {
		i.private.Consumption = map[string]upkeep{}
	}
	for user, p := range i.gameplay {
		w := i.private.Wallets[user]
		if w.FoodDebt < 0 || w.FoodDebt > 0 && (legacy || w.Resources[economy.Food-1] != 0) {
			return ErrInvalidState
		}
		if p.Status() != player.Active {
			continue
		}
		if legacy {
			if err := i.initConsumption(user, now); err != nil {
				return err
			}
		}
		if _, ok := i.private.Consumption[user]; !ok {
			return ErrInvalidState
		}
	}
	for user, s := range i.private.Consumption {
		id := consumptionPrefix + user
		t, ok := i.tasks.Get(id)
		if i.gameplay[user].Status() != player.Active || !ok || t.Type != "consumption" || t.OwnerID != user || t.OwnerType != scheduler.Player || !t.Recurring || t.Paused || s.Interval < time.Millisecond || t.Interval != s.Interval || t.Cycle != s.Interval || s.Last.IsZero() || !t.Due.After(s.Last) || t.Due.Sub(s.Last) > s.Interval || s.Base < 0 || !s.Work.Valid() {
			return ErrInvalidState
		}
		for key, v := range s.Modifiers {
			if key == "" || v < 0 || v > 100000 {
				return ErrInvalidState
			}
		}
		for key, v := range s.Characters {
			if v < 0 || v > 100000 || !hasCharacter(i.gameplay[user], key) {
				return ErrInvalidState
			}
		}
		expected[id] = true
	}
	return nil
}
