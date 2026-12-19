package loadout

import (
	"errors"
	"game/internal/character"
	"slices"
)

var ErrInvalid = errors.New("invalid loadout")

func Lock(c character.Catalog, d Draft) (Locked, error) {
	hero, ok := c.Lookup(d.HeroID)
	profs := character.Professions()
	if !ok || !hero.Hero || len(d.Slots) != len(profs)*slotsPerProfession {
		return Locked{}, ErrInvalid
	}
	l := Locked{hero: hero}
	var counts [len(profs)]int
	seen := make(map[string]bool, len(d.Slots))
	for _, s := range d.Slots {
		t, ok := c.Lookup(s.TemplateID)
		if !ok || t.Hero || t.Profession != s.Profession || t.Cost != s.Cost {
			return Locked{}, ErrInvalid
		}
		row := slices.Index(profs[:], s.Profession)
		if seen[t.ID] || counts[row] == slotsPerProfession {
			return Locked{}, ErrInvalid
		}
		seen[t.ID] = true
		l.slots[row][counts[row]] = t
		counts[row]++
	}
	return l, nil
}

// FromTemplates validates a self-contained saved preset against its own values.
func FromTemplates(templates []character.Template) (Locked, error) {
	c, err := character.NewCatalog(templates)
	if err != nil {
		return Locked{}, err
	}
	var d Draft
	for _, t := range templates {
		if t.Hero {
			if d.HeroID != "" {
				return Locked{}, ErrInvalid
			}
			d.HeroID = t.ID
		} else {
			d.Slots = append(d.Slots, Slot{t.Profession, t.Cost, t.ID})
		}
	}
	return Lock(c, d)
}

var preset = func() Locked {
	l, err := FromTemplates(character.DefaultTemplates())
	if err != nil {
		panic(err)
	}
	return l
}()

func Default() Locked { return preset }
