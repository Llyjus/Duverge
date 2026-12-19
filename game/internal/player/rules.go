package player

import (
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/population"
	"game/internal/power"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"
)

func validOwner(id string) bool {
	return id != "" && utf8.ValidString(id)
}

func starters(l loadout.Locked) []character.Profession {
	var out []character.Profession
	for _, p := range character.Professions() {
		if _, ok := l.Lookup(p, 1); ok {
			out = append(out, p)
		}
	}
	return out
}

func New(owner string, l loadout.Locked) (State, error) {
	if !validOwner(owner) || !l.Hero().Hero {
		return State{}, ErrInvalid
	}
	s := State{owner: owner, status: Initializing, hp: InitialHP, maxHP: InitialHP, preset: l}
	if err := s.Transition(Active); err != nil {
		return State{}, err
	}
	for _, p := range starters(l) {
		if _, err := s.Add(p, 1); err != nil {
			return State{}, err
		}
	}
	return s, nil
}

func (s *State) replace(roster []character.Instance) error {
	totals, err := power.Sum(roster)
	if err != nil {
		return err
	}
	if len(roster) < len(s.roster) && len(s.imported) > 0 {
		var retained map[string]character.Instance
		for _, c := range roster {
			if src, ok := s.imported[c.ID]; ok {
				if retained == nil {
					retained = make(map[string]character.Instance)
				}
				retained[c.ID] = src
			}
		}
		s.imported = retained
	}
	s.roster = roster
	s.attributes = Attributes{population.Count(roster), totals}
	return nil
}

// IDs are match-local, partitioned by owner, and never reused after removal.
func idFor(owner string, n uint64) string { return owner + ":" + strconv.FormatUint(n, 10) }

func (s *State) Add(p character.Profession, cost int) (character.Instance, error) {
	t, ok := s.preset.Lookup(p, cost)
	if s.status != Active || !ok || s.serial == math.MaxUint64 {
		return character.Instance{}, ErrInvalid
	}
	c := character.Instance{ID: idFor(s.owner, s.serial+1), OwnerID: s.owner, Template: t, Status: character.Idle}
	if err := s.replace(append(slices.Clip(s.roster), c)); err != nil {
		return character.Instance{}, err
	}
	s.serial++
	return c.Clone(), nil
}

func (s *State) edit(id string, change func(*character.Instance)) error {
	if s.status != Active {
		return ErrInvalid
	}
	for j, c := range s.roster {
		if c.ID != id {
			continue
		}
		next := slices.Clone(s.roster)
		if change == nil {
			next = slices.Delete(next, j, j+1)
		} else {
			change(&next[j])
		}
		return s.replace(next)
	}
	return ErrNotFound
}

func (s *State) Remove(id string) error { return s.edit(id, nil) }
func (s *State) SetModifier(id string, delta power.Points) error {
	return s.edit(id, func(c *character.Instance) { c.Modifier = delta })
}
func (s *State) SetStatus(id string, status character.Status) error {
	return s.edit(id, func(c *character.Instance) { c.Status = status })
}

func Restore(cp Snapshot) (State, error) {
	if cp.MaxHP == 0 {
		cp.MaxHP = InitialHP
	}
	if !validOwner(cp.OwnerID) || (cp.Status != Active && cp.Status != Eliminated && cp.Status != Finished) || cp.BaseHP < 0 || (cp.BaseHP == 0 && cp.Status == Active) || cp.Defense < 0 || cp.MaxHP < 1 || cp.BaseHP > cp.MaxHP {
		return State{}, ErrInvalid
	}
	l, err := loadout.FromTemplates(cp.Templates)
	if err != nil {
		return State{}, err
	}
	initial := uint64(len(starters(l)))
	if cp.Serial < initial {
		return State{}, ErrInvalid
	}
	s := State{owner: cp.OwnerID, status: cp.Status, hp: cp.BaseHP, maxHP: cp.MaxHP, defense: cp.Defense, preset: l, serial: cp.Serial}
	seen := map[string]bool{}
	sources := map[string]bool{}
	for _, c := range cp.Roster {
		n, valid := instanceSerial(c)
		t, ok := l.ByID(c.Template.ID)
		if src, imported := cp.Imported[c.ID]; imported {
			if n <= initial || !validSource(src, s.owner) || src.Modifier != 0 || sources[src.ID] {
				return State{}, ErrInvalid
			}
			sources[src.ID] = true
			t, ok = src.Template, true
		}
		if !ok || !t.Equal(c.Template) || c.OwnerID != s.owner || !valid || n > s.serial || seen[c.ID] {
			return State{}, ErrInvalid
		}
		seen[c.ID] = true
	}
	if len(sources) != len(cp.Imported) {
		return State{}, ErrInvalid
	}
	s.imported = cloneImports(cp.Imported)
	if err := s.replace(cloneRoster(cp.Roster)); err != nil {
		return State{}, err
	}
	return s, nil
}

// AddBatch creates a distinct copy per slot and recalculates totals once.
func (s *State) AddBatch(p character.Profession, cost, n int) error {
	t, ok := s.preset.Lookup(p, cost)
	if !ok {
		return ErrInvalid
	}
	return s.addBatch(t, n)
}

func (s *State) AddBatchByID(id string, n int) error {
	t, ok := s.preset.ByID(id)
	if !ok {
		return ErrInvalid
	}
	return s.addBatch(t, n)
}

func (s *State) addBatch(t character.Template, n int) error {
	if s.status != Active || n <= 0 || n > 100 || uint64(n) > math.MaxUint64-s.serial {
		return ErrInvalid
	}
	roster := slices.Grow(slices.Clip(s.roster), n)
	for j := 1; j <= n; j++ {
		roster = append(roster, character.Instance{ID: idFor(s.owner, s.serial+uint64(j)), OwnerID: s.owner, Template: t.Clone(), Status: character.Idle})
	}
	if err := s.replace(roster); err != nil {
		return err
	}
	s.serial += uint64(n)
	return nil
}

// RemoveMilitary validates the whole deployment and recalculates totals once.
func (s *State) RemoveMilitary(ids []string) error {
	if s.status != Active || len(ids) > len(s.roster) {
		return ErrInvalid
	}
	dead := make(map[string]bool, len(ids))
	for _, id := range ids {
		dead[id] = true
	}
	next := make([]character.Instance, 0, len(s.roster)-len(ids))
	for _, c := range s.roster {
		if !dead[c.ID] {
			next = append(next, c)
			continue
		}
		if c.Template.Profession != character.Military || c.Status != character.Idle {
			return ErrInvalid
		}
	}
	if len(next)+len(ids) != len(s.roster) {
		return ErrInvalid
	}
	return s.replace(next)
}
