package loadout

import "game/internal/character"

type Slot struct {
	Profession character.Profession
	Cost       int
	TemplateID string
}
type Draft struct {
	HeroID string
	Slots  []Slot
}

// Locked owns its templates. The catalog and the draft can be discarded.
type Locked struct {
	hero  character.Template
	slots [3][character.MaxCost]character.Template
}

func (l Locked) Hero() character.Template { return l.hero.Clone() }
func (l Locked) Lookup(p character.Profession, cost int) (character.Template, bool) {
	if cost < 1 || cost > character.MaxCost {
		return character.Template{}, false
	}
	for j, prof := range character.Professions() {
		if prof == p {
			t := l.slots[j][cost-1]
			return t.Clone(), t.ID != ""
		}
	}
	return character.Template{}, false
}
func (l Locked) Templates() []character.Template {
	out := []character.Template{l.Hero()}
	for _, row := range l.slots {
		for _, t := range row {
			out = append(out, t.Clone())
		}
	}
	return out
}
