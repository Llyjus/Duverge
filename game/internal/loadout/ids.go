package loadout

import "game/internal/character"

// LockIDs accepts a hero followed by five slots per profession in Professions order.
func LockIDs(ids []string) (Locked, error) {
	profs := character.Professions()
	if len(ids) != 1+len(profs)*slotsPerProfession {
		return Locked{}, ErrInvalid
	}
	catalog := character.Roster()
	draft := Draft{HeroID: ids[0], Slots: make([]Slot, 0, len(ids)-1)}
	for index, id := range ids[1:] {
		t, ok := catalog.Lookup(id)
		if !ok {
			return Locked{}, ErrInvalid
		}
		draft.Slots = append(draft.Slots, Slot{Profession: profs[index/slotsPerProfession], Cost: t.Cost, TemplateID: id})
	}
	return Lock(catalog, draft)
}
