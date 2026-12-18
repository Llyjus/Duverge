package instance_test

import (
	"game/internal/character"
	"game/internal/loadout"
	"slices"
	"testing"
)

func TestPhase2Loadout(t *testing.T) {
	v := character.DefaultTemplates()
	v[1].PassiveIDs = []string{"defense"}
	catalog, err := character.NewCatalog(v)
	if err != nil {
		t.Fatal(err)
	}
	draft := func() loadout.Draft {
		d := loadout.Draft{HeroID: v[0].ID}
		for _, c := range v[1:] {
			d.Slots = append(d.Slots, loadout.Slot{Profession: c.Profession, Cost: c.Cost, TemplateID: c.ID})
		}
		return d
	}
	for name, change := range map[string]func(*loadout.Draft){
		"missing hero":     func(d *loadout.Draft) { d.HeroID = "" },
		"unknown hero":     func(d *loadout.Draft) { d.HeroID = "other" },
		"ordinary hero":    func(d *loadout.Draft) { d.HeroID = v[1].ID },
		"14 slots":         func(d *loadout.Draft) { d.Slots = d.Slots[1:] },
		"16 slots":         func(d *loadout.Draft) { d.Slots = append(d.Slots, d.Slots[0]) },
		"duplicate slot":   func(d *loadout.Draft) { d.Slots[0] = d.Slots[1] },
		"wrong profession": func(d *loadout.Draft) { d.Slots[0].Profession = character.Production },
		"wrong cost":       func(d *loadout.Draft) { d.Slots[0].Cost = 2 },
		"hero in slot":     func(d *loadout.Draft) { d.Slots[0].TemplateID = d.HeroID },
		"unknown slot":     func(d *loadout.Draft) { d.Slots[0].TemplateID = "unknown" },
	} {
		t.Run(name, func(t *testing.T) {
			d := draft()
			change(&d)
			if _, err := loadout.Lock(catalog, d); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	t.Run("shuffled slots", func(t *testing.T) {
		d := draft()
		slices.Reverse(d.Slots)
		l, err := loadout.Lock(catalog, d)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range d.Slots {
			c, ok := l.Lookup(s.Profession, s.Cost)
			if !ok || c.ID != s.TemplateID {
				t.Fatal(s, c)
			}
		}
	})
	t.Run("locked deep copy", func(t *testing.T) {
		d := draft()
		l, err := loadout.Lock(catalog, d)
		if err != nil {
			t.Fatal(err)
		}
		d.Slots[0].TemplateID = "other"
		l.Templates()[1].PassiveIDs[0] = "other"
		c, _ := l.Lookup(character.Military, 1)
		c.PassiveIDs[0] = "x"
		got, _ := l.Lookup(character.Military, 1)
		if !got.Equal(v[1]) {
			t.Fatal(got)
		}
	})
	t.Run("multiple heroes", func(t *testing.T) {
		if _, err := loadout.FromTemplates(append(v, character.Template{Hero: true, ID: "a"})); err == nil {
			t.Fatal("accepted")
		}
	})
}
