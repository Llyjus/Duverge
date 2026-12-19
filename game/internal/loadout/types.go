package loadout

import "game/internal/character"

const slotsPerProfession = 5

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
	slots [3][slotsPerProfession]character.Template
}

func (l Locked) Hero() character.Template { return l.hero.Clone() }

// ByID returns a recruitable template, excluding the hero.
func (l Locked) ByID(id string) (character.Template, bool) {
	for _, row := range l.slots {
		for _, t := range row {
			if id != "" && t.ID == id {
				return t.Clone(), true
			}
		}
	}
	return character.Template{}, false
}

// Lookup succeeds only when the profession and cost identify one template.
func (l Locked) Lookup(p character.Profession, cost int) (character.Template, bool) {
	var match character.Template
	for j, prof := range character.Professions() {
		if prof != p {
			continue
		}
		for _, t := range l.slots[j] {
			if t.Cost != cost {
				continue
			}
			if match.ID != "" {
				return character.Template{}, false
			}
			match = t
		}
	}
	return match.Clone(), match.ID != ""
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
