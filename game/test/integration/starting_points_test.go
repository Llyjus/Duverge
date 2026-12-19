package instance_test

import (
	"game/internal/recruitment"
	"testing"
	"testing/synctest"
	"time"
)

func TestOpeningPointsAndFirstRecruit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := emptyMatch(t, "a")
		s, _ := i.Gameplay("a")
		if len(s.Roster()) != 0 || s.Attributes().Population.Total() != 0 {
			t.Fatal(s.Attributes())
		}
		time.Sleep(15 * time.Second)
		synctest.Wait()
		w, _ := i.Wallet("a")
		v, _ := i.ExplorationView("a")
		if w.Resources[0] != 150 || w.Recruitment.Balance != 2 || w.Recruitment.Dedicated != (recruitment.Dedicated{Military: 1, Production: 1, Exploration: 1}) || !v.Paused {
			t.Fatal(w, v)
		}
		if _, err := i.Recruit("g", "a", 1, []byte(`{"template_id":"exploration-4","quantity":1}`)); err == nil {
			t.Fatal("spent a different profession's point")
		}
		_, err := i.Recruit("g", "a", 1, []byte(`{"template_id":"exploration-3","quantity":1}`))
		productionOK(t, err)
		_, err = i.Reconnect("g", "a")
		productionOK(t, err)
		v, _ = i.ExplorationView("a")
		w, _ = i.Wallet("a")
		if v.Paused || v.Population != 1 || v.RemainingMS != 10000 || w.Recruitment.Balance != 0 || w.Recruitment.Dedicated != (recruitment.Dedicated{Military: 1, Production: 1}) {
			t.Fatal(w, v)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		w, _ = i.Wallet("a")
		if w.Resources[0] != 145 {
			t.Fatal("expected five seconds of upkeep", w)
		}
	})
}
