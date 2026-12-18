package instance_test

import (
	"game/internal/character"
	"slices"
	"testing"
)

func TestPhase2Catalog(t *testing.T) {
	for name, change := range map[string]func(*character.Template){
		"empty ID":             func(c *character.Template) { c.ID = "" },
		"space ID":             func(c *character.Template) { c.ID = " " },
		"unknown profession":   func(c *character.Template) { c.Profession = "other" },
		"zero cost":            func(c *character.Template) { c.Cost = 0 },
		"six cost":             func(c *character.Template) { c.Cost = 6 },
		"negative base":        func(c *character.Template) { c.Base = -1 },
		"zero base":            func(c *character.Template) { c.Base = 0 },
		"empty passive":        func(c *character.Template) { c.PassiveIDs = []string{"a", ""} },
		"hero with occupation": func(c *character.Template) { c.Hero = true },
	} {
		t.Run(name, func(t *testing.T) {
			v := character.DefaultTemplates()[1]
			change(&v)
			if _, err := character.NewCatalog([]character.Template{v}); err == nil {
				t.Fatal("invalid template accepted")
			}
		})
	}
	t.Run("duplicate ID", func(t *testing.T) {
		v := character.DefaultTemplates()
		v[2].ID = v[1].ID
		if _, err := character.NewCatalog(v); err == nil {
			t.Fatal("duplicate")
		}
	})
	t.Run("catalog owns passives", func(t *testing.T) {
		v := character.DefaultTemplates()
		v[0].PassiveIDs = []string{"a"}
		c, err := character.NewCatalog(v)
		if err != nil {
			t.Fatal(err)
		}
		v[0].PassiveIDs[0] = "b"
		a, ok := c.Lookup(v[0].ID)
		if !ok || a.PassiveIDs[0] != "a" {
			t.Fatal(a)
		}
		a.PassiveIDs[0] = "c"
		b, _ := c.Lookup(a.ID)
		if b.PassiveIDs[0] != "a" {
			t.Fatal(b)
		}
	})
	t.Run("unknown template", func(t *testing.T) {
		var c character.Catalog
		if _, ok := c.Lookup("missing"); ok {
			t.Fatal("found")
		}
	})
	t.Run("deduplicate within and across sources", func(t *testing.T) {
		hero := character.Template{PassiveIDs: []string{"z", "a", "z"}}
		units := []character.Instance{{Template: character.Template{PassiveIDs: []string{"b", "z"}}}}
		if got := character.GlobalPassives(hero, units); !slices.Equal(got, []string{"a", "b", "z"}) {
			t.Fatal(got)
		}
	})
}
