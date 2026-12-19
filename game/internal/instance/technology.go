package instance

import (
	"game/internal/player"
	"game/internal/technology"
	"maps"
	"math"
	"time"
)

// Technology returns a detached snapshot for trusted game logic.
func (i *GameInstance) Technology(user string) (technology.State, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	_, ok := i.gameplay[user]
	return i.private.Technologies[user].Clone(), ok
}

func (i *GameInstance) UpgradeTechnology(gateway, user string, seq uint64, level int, material string) (Update, error) {
	return i.UpgradeWithCatalyst(gateway, user, seq, level, material, "")
}
func (i *GameInstance) UpgradeWithCatalyst(gateway, user string, seq uint64, level int, material, catalyst string) (Update, error) {
	return i.editTechnology(gateway, user, seq, func(s technology.State, w *Wallet, at time.Time) (technology.State, error) {
		next, stock, err := s.UpgradeWith(user, w.Resources, level, material, catalyst, at, i.techRules)
		w.Resources = stock
		return next, err
	})
}

// Level, inventory, accepted sequence and checkpoint are one transaction.
// Only a successful action replaces the shared technology map.
func (i *GameInstance) editTechnology(gateway, user string, seq uint64, edit func(technology.State, *Wallet, time.Time) (technology.State, error)) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	err := i.transact(user, time.Now(), func(at time.Time) error {
		w := i.private.Wallets[user]
		next, err := edit(i.private.Technologies[user], &w, at.UTC())
		if err != nil {
			return err
		}
		i.saveTechnology(user, next)
		i.private.Wallets[user] = w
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
func (i *GameInstance) saveTechnology(user string, next technology.State) {
	states := maps.Clone(i.private.Technologies)
	if states == nil {
		states = make(map[string]technology.State)
	}
	states[user] = next
	i.private.Technologies = states
}

// RegisterTechnology is a trusted server hook. No gameplay effects are
// registered by default. Providers run under the instance lock.
func (i *GameInstance) RegisterTechnology(rules technology.Providers) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.techRules = rules
}

// GrantCatalyst accepts a unique item instance from trusted game systems.
// No client command can grant or change the source of an item.
func (i *GameInstance) GrantCatalyst(user, id, source string) error {
	return i.privateEdit(user, func(time.Time) error {
		next, err := i.private.Technologies[user].Grant(id, source)
		if err != nil {
			return err
		}
		i.saveTechnology(user, next)
		return nil
	})
}

func (i *GameInstance) UseManaStone(gateway, user string, seq uint64) (Update, error) {
	return i.editTechnology(gateway, user, seq, func(s technology.State, w *Wallet, at time.Time) (technology.State, error) {
		next, stock, err := s.Mutate(user, w.Resources, at, i.techRules.Mutations)
		w.Resources = stock
		return next, err
	})
}
