package instance_test

import (
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/power"
	"math"
	"testing"
)

func TestPhase2Power(t *testing.T) {
	for p, want := range map[character.Profession][]power.Points{
		character.Military:    {1000, 1000, 2000, 2000, 4000},
		character.Production:  {1000, 1800, 2800, 3800, 5000},
		character.Exploration: {1000, 2000, 3000, 4000, 5000},
	} {
		t.Run(string(p)+" default curve", func(t *testing.T) {
			for j, v := range want {
				c, ok := loadout.Default().Lookup(p, j+1)
				if !ok || c.Base != v {
					t.Fatal(c, v)
				}
			}
		})
	}
	t.Run("fixed point repeated additions", func(t *testing.T) {
		s := playerWithEachProfession(t)
		for range 10 {
			if _, err := s.Add(character.Production, 2); err != nil {
				t.Fatal(err)
			}
		}
		if s.Attributes().Power.Production != (power.Value{Base: 19000, Effective: 19000}) {
			t.Fatal(s.Attributes())
		}
	})
	t.Run("independent modifier", func(t *testing.T) {
		s := playerWithEachProfession(t)
		before := s.Attributes()
		if err := s.SetModifier(s.Roster()[2].ID, 375); err != nil {
			t.Fatal(err)
		}
		before.Power.Exploration.Effective += 375
		if before != s.Attributes() {
			t.Fatal(s.Attributes())
		}
	})
	t.Run("zero effective", func(t *testing.T) {
		s := playerWithEachProfession(t)
		if s.SetModifier(s.Roster()[1].ID, -power.One) != nil || s.Attributes().Power.Production.Effective != 0 || s.Attributes().Population.Total() != 3 {
			t.Fatal(s.Attributes())
		}
	})
	t.Run("individual overflow", func(t *testing.T) {
		s := playerWithEachProfession(t)
		if s.SetModifier(s.Roster()[0].ID, math.MaxInt64) == nil {
			t.Fatal("accepted overflow")
		}
	})
	t.Run("sum overflow", func(t *testing.T) {
		s := playerWithEachProfession(t)
		if err := s.SetModifier(s.Roster()[0].ID, math.MaxInt64-power.One); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Add(character.Military, 1); err == nil || s.Attributes().Population.Total() != 3 {
			t.Fatal("accepted overflow")
		}
	})
}
