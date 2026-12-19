package instance

import (
	"game/internal/character"
	"testing"
	"time"
)

// Existing battle, work and hunger scenarios start after the player selects
// one unit of each profession. Keep their game action sequences independent.
func staffFixture(t *testing.T, i *GameInstance, user string) {
	t.Helper()
	scoutOK(t, i.privateEdit(user, func(at time.Time) error {
		s, w := i.gameplay[user], i.private.Wallets[user]
		if err := i.accrueFood(user, at); err != nil {
			return err
		}
		for _, p := range character.Professions() {
			if err := w.Recruitment.SpendFor(p, 1); err != nil {
				return err
			}
			if _, err := s.Add(p, 1); err != nil {
				return err
			}
		}
		i.gameplay[user], i.private.Wallets[user] = s, w
		return nil
	}))
}
