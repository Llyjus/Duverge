package character

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"
)

func NewCatalog(templates []Template) (Catalog, error) {
	c := Catalog{entries: make(map[string]Template, len(templates))}
	for _, t := range templates {
		if err := t.Validate(); err != nil {
			return Catalog{}, err
		}
		if _, ok := c.entries[t.ID]; ok {
			return Catalog{}, fmt.Errorf("duplicate template %q", t.ID)
		}
		c.entries[t.ID] = t.Clone()
	}
	return c, nil
}

func (c Catalog) Lookup(id string) (Template, bool) { t, ok := c.entries[id]; return t.Clone(), ok }

// DefaultTemplates returns fresh example data for the initial preset.
func DefaultTemplates() []Template {
	out := []Template{{ID: "pioneer", Name: "开拓者", Hero: true}}
	for _, row := range []struct {
		p     Profession
		names [5]string
		base  [5]Points
	}{
		{Military, [5]string{"民兵", "盾兵", "骑士", "攻城兵", "皇家卫士"}, [5]Points{1000, 1000, 2000, 2000, 4000}},
		{Production, [5]string{"农夫", "园艺师", "地质学家", "炼金术师", "自然贤者"}, [5]Points{1000, 1800, 2800, 3800, 5000}},
		{Exploration, [5]string{"侦察兵", "猎人", "测绘师", "情报员", "预言家"}, [5]Points{1000, 2000, 3000, 4000, 5000}},
	} {
		for j, name := range row.names {
			out = append(out, Template{ID: fmt.Sprintf("%s-%d", row.p, j+1), Name: name, Profession: row.p, Cost: j + 1, Base: row.base[j]})
		}
	}
	return out
}

func (c Instance) Validate() error {
	if c.ID == "" || !utf8.ValidString(c.ID) || c.OwnerID == "" || !utf8.ValidString(c.OwnerID) || c.Template.Hero || (c.Status != Idle && c.Status != Working && c.Status != Trapped) {
		return errors.New("invalid character instance")
	}
	if err := c.Template.Validate(); err != nil {
		return err
	}
	if c.Modifier < -c.Template.Base || c.Modifier > math.MaxInt64-c.Template.Base {
		return errors.New("invalid effective power")
	}
	return nil
}

// GlobalPassives derives a stable set from current sources, including the hero.
func GlobalPassives(hero Template, roster []Instance) []string {
	seen := map[string]bool{}
	var result []string
	add := func(key string) {
		if key != "" && !seen[key] {
			seen[key] = true
			result = append(result, key)
		}
	}
	for _, key := range hero.PassiveIDs {
		add(key)
	}
	for _, c := range roster {
		for _, key := range c.Template.PassiveIDs {
			add(key)
		}
	}
	slices.Sort(result)
	return result
}
