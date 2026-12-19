package technology

import (
	"game/internal/economy"
	"time"
)

type Mutation struct {
	Effect string    `json:"effect"`
	At     time.Time `json:"at"`
}

// MutationProvider returns an effect ID without side effects. Ordinals start at one.
type MutationProvider interface {
	Mutation(user string, ordinal int) (string, error)
}

func validMutations(s State) bool {
	if len(s.Mutations) == 0 {
		return true
	}
	if s.Level != 4 {
		return false
	}
	previous := s.History[s.Level-1].At
	for _, m := range s.Mutations {
		if !validID(m.Effect) || m.At.Before(previous) {
			return false
		}
		previous = m.At
	}
	return true
}

// Mutate spends one mana stone only when an explicit level-four mutation succeeds.
func (s State) Mutate(user string, stock economy.Inventory, at time.Time, provider MutationProvider) (State, economy.Inventory, error) {
	if provider == nil || !validID(user) || s.Level != 4 || !s.Valid() || !stock.Valid() {
		return s, stock, ErrInvalid
	}
	n := len(s.Mutations)
	previous := s.History[s.Level-1].At
	if n > 0 {
		previous = s.Mutations[n-1].At
	}
	if at.Before(previous) {
		return s, stock, ErrInvalid
	}
	remaining := stock
	if err := remaining.Spend(economy.ManaStone, 1); err != nil {
		return s, stock, err
	}
	effect, err := provider.Mutation(user, n+1)
	if err != nil {
		return s, stock, err
	}
	if !validID(effect) {
		return s, stock, ErrInvalid
	}
	next := s.Clone()
	next.Mutations = append(next.Mutations, Mutation{Effect: effect, At: at})
	return next, remaining, nil
}
