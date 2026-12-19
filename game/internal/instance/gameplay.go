package instance

import (
	"errors"
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/player"
	"game/internal/power"
	"game/internal/visibility"
	"maps"
	"time"
)

const MaxPlayers = 4

var ErrFull = errors.New("instance full")

// Gameplay is an internal, copy-on-write view, never a broadcast payload.
func (i *GameInstance) Gameplay(user string) (player.State, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	s, ok := i.gameplay[user]
	return s, ok
}

// Only trusted game logic can edit gameplay. Movement revisions are unchanged.
func (i *GameInstance) editPlayer(user string, edit func(*player.State) error) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	_, ok := i.gameplay[user]
	if !ok || !i.acceptsInput() {
		return ErrInvalidState
	}
	return i.transact(user, time.Now(), func(at time.Time) error {
		if err := i.accrueFood(user, at); err != nil {
			return err
		}
		next := i.gameplay[user]
		if err := edit(&next); err != nil {
			return err
		}
		i.gameplay[user] = next
		if next.Status() != player.Active {
			return i.stopPlayer(user, at)
		}
		return nil
	})
}

func (i *GameInstance) AddCharacter(user string, p character.Profession, cost int) (character.Instance, error) {
	var c character.Instance
	err := i.editPlayer(user, func(s *player.State) error {
		var err error
		c, err = s.Add(p, cost)
		return err
	})
	if err != nil {
		return character.Instance{}, err
	}
	return c, nil
}
func (i *GameInstance) RemoveCharacter(user, id string) error {
	return i.editPlayer(user, func(s *player.State) error {
		if i.boundWorker(user, id) || i.battleLocked(id) || i.offered(id) {
			return ErrInvalidState
		}
		if err := s.Remove(id); err != nil {
			return err
		}
		if s, ok := i.private.Consumption[user]; ok {
			s.Characters = maps.Clone(s.Characters)
			delete(s.Characters, id)
			i.private.Consumption[user] = s
		}
		if prod, ok := i.private.Production[user]; ok {
			prod.Efficiency = maps.Clone(prod.Efficiency)
			delete(prod.Efficiency, id)
			i.private.Production[user] = prod
		}
		i.revokeSource(user, visibility.Source{Kind: visibility.Character, ID: id})
		return nil
	})
}
func (i *GameInstance) SetCharacterModifier(user, id string, delta power.Points) error {
	return i.editPlayer(user, func(s *player.State) error { return s.SetModifier(id, delta) })
}
func (i *GameInstance) SetCharacterStatus(user, id string, status character.Status) error {
	return i.editPlayer(user, func(s *player.State) error {
		if status == character.Trapped || i.boundWorker(user, id) || i.battleLocked(id) || i.offered(id) {
			return ErrInvalidState
		}
		return s.SetStatus(id, status)
	})
}

func (i *GameInstance) restoreGameplay(saved map[string]player.Snapshot) error {
	// V1 checkpoints from before gameplay have no such field. Keep all their
	// existing users, including any room already larger than the current limit.
	if saved != nil && len(saved) != len(i.players) {
		return player.ErrInvalid
	}
	for user := range i.players {
		var s player.State
		var err error
		if saved == nil {
			s, err = player.New(user, loadout.Default())
		} else {
			for _, src := range saved[user].Imported {
				if _, ok := i.players[src.OwnerID]; !ok {
					return player.ErrInvalid
				}
			}
			s, err = player.Restore(saved[user])
		}
		if err != nil {
			return err
		}
		if s.OwnerID() != user {
			return player.ErrInvalid
		}
		i.gameplay[user] = s
	}
	return nil
}

func (i *GameInstance) TransitionPlayer(user string, to player.Status) error {
	return i.editPlayer(user, func(s *player.State) error { return s.Transition(to) })
}
