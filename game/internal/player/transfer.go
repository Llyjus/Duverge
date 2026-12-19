package player

import (
	"game/internal/character"
	"math"
	"slices"
	"strconv"
	"strings"
)

func instanceSerial(c character.Instance) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(c.ID, c.OwnerID+":"), 10, 64)
	return n, err == nil && n > 0 && idFor(c.OwnerID, n) == c.ID
}

func validSource(c character.Instance, buyer string) bool {
	n, valid := instanceSerial(c)
	return valid && (n > 3 || n == 1 && c.Template.Cost == 1) && c.OwnerID != buyer && c.Status == character.Idle && c.Template.Profession == character.Military && c.Validate() == nil
}

func cloneImports(src map[string]character.Instance) map[string]character.Instance {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]character.Instance, len(src))
	for id, c := range src {
		out[id] = c.Clone()
	}
	return out
}

// ExportMilitary returns detached units in the requested order.
func (s *State) ExportMilitary(ids []string) ([]character.Instance, error) {
	if len(ids) == 0 || len(ids) > len(s.roster) {
		return nil, ErrInvalid
	}
	positions := make(map[string]int, len(ids))
	for i, id := range ids {
		positions[id] = i
	}
	units := make([]character.Instance, len(ids))
	for _, c := range s.roster {
		if i, ok := positions[c.ID]; ok {
			units[i] = c.Clone()
		}
	}
	if err := s.RemoveMilitary(ids); err != nil {
		return nil, err
	}
	return units, nil
}

// ImportMilitary accepts trusted exports. Save the original identity and
// template separately so restoring a purchase never changes recruitment.
func (s *State) ImportMilitary(units []character.Instance) error {
	if s.status != Active || len(units) == 0 || uint64(len(units)) > math.MaxUint64-s.serial {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(s.imported)+len(units))
	for _, src := range s.imported {
		seen[src.ID] = true
	}
	imports := make(map[string]character.Instance, len(s.imported)+len(units))
	for id, src := range s.imported {
		imports[id] = src
	}
	next := slices.Grow(slices.Clip(s.roster), len(units))
	serial := s.serial
	for _, src := range units {
		if !validSource(src, s.owner) || seen[src.ID] {
			return ErrInvalid
		}
		seen[src.ID] = true
		serial++
		src = src.Clone()
		src.Modifier = 0
		id := idFor(s.owner, serial)
		imports[id] = src
		next = append(next, character.Instance{ID: id, OwnerID: s.owner, Template: src.Template, Status: character.Idle})
	}
	if err := s.replace(next); err != nil {
		return err
	}
	s.serial, s.imported = serial, imports
	return nil
}
