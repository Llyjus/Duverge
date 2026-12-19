package player

import "game/internal/power"

func (s *State) DamageBase(amount int) error {
	if s == nil || s.status != Active || amount < 0 {
		return ErrInvalid
	}
	s.hp -= min(s.hp, amount)
	if s.hp == 0 {
		return s.Transition(Eliminated)
	}
	return nil
}

func (s State) MaxBaseHP() int            { return s.maxHP }
func (s State) BaseDefense() power.Points { return s.defense }

// Trusted technology rules supply aggregate values. Raising the cap does
// not heal a base, and repairs cannot revive an eliminated player.
func (s *State) SetBaseStats(capacity int, defense power.Points) error {
	if s.status != Active || capacity < 1 || defense < 0 {
		return ErrInvalid
	}
	s.maxHP = capacity
	s.defense = defense
	s.hp = min(s.hp, capacity)
	return nil
}
func (s *State) RepairBase(amount int) error {
	if s.status != Active || amount <= 0 {
		return ErrInvalid
	}
	s.hp += min(amount, s.maxHP-s.hp)
	return nil
}

// ClearEliminated retires the entire roster after releasing world bindings.
func (s *State) ClearEliminated() error {
	if s.status != Eliminated {
		return ErrInvalid
	}
	return s.replace(nil)
}
