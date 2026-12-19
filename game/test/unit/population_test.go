package instance_test

import (
	"game/internal/character"
	"game/internal/population"
	"testing"
)

func TestPhase2Population(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if population.Count(nil).Total() != 0 {
			t.Fatal("nonzero")
		}
	})
	t.Run("hero excluded", func(t *testing.T) {
		s := playerWithEachProfession(t)
		if s.Attributes().Population != (population.Counts{Military: 1, Production: 1, Exploration: 1}) {
			t.Fatal(s.Attributes())
		}
	})
	for _, p := range character.Professions() {
		t.Run(string(p)+" high cost still one", func(t *testing.T) {
			s := playerWithEachProfession(t)
			c, err := s.Add(p, 5)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetStatus(c.ID, character.Working); err != nil {
				t.Fatal(err)
			}
			n := s.Attributes().Population
			if n.Total() != 4 || map[character.Profession]int{character.Military: n.Military, character.Production: n.Production, character.Exploration: n.Exploration}[p] != 2 {
				t.Fatal(n)
			}
			if s.Remove(c.ID) != nil || s.Attributes().Population.Total() != 3 {
				t.Fatal(s.Attributes())
			}
		})
	}
	t.Run("no roster cap", func(t *testing.T) {
		s := playerWithEachProfession(t)
		for range 128 {
			if _, err := s.Add(character.Production, 5); err != nil {
				t.Fatal(err)
			}
		}
		if s.Attributes().Population.Production != 129 || s.Attributes().Population.Total() != 131 {
			t.Fatal(s.Attributes())
		}
	})
}
