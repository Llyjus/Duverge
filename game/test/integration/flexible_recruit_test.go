package instance_test

import (
	"game/internal/character"
	"game/internal/loadout"
	"testing"
	"testing/synctest"
	"time"
)

func TestRecruitSameCostByID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := gameplayMatch(t)
		templates := character.DefaultTemplates()
		for j := range templates {
			if templates[j].Profession == character.Military {
				templates[j].Cost = 1
			}
		}
		preset, err := loadout.FromTemplates(templates)
		productionOK(t, err)
		_, err = i.JoinWithLoadout("g", "r", "a", preset)
		productionOK(t, err)
		time.Sleep(31 * time.Second)
		for _, raw := range []string{`{"profession":"military","cost":1,"quantity":1}`, `{"template_id":"pioneer","quantity":1}`, `{"template_id":"military-5","quantity":1,"cost":1}`} {
			if _, err = i.Recruit("g", "a", 1, []byte(raw)); err == nil {
				t.Fatal(raw)
			}
		}
		_, err = i.Recruit("g", "a", 1, []byte(`{"template_id":"military-5","quantity":1}`))
		productionOK(t, err)
		s, _ := i.Gameplay("a")
		roster := s.Roster()
		if roster[len(roster)-1].Template.ID != "military-5" {
			t.Fatal(roster)
		}
	})
}
