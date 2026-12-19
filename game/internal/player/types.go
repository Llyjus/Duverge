package player

import (
	"errors"
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/population"
	"game/internal/power"
	"slices"
)

const InitialHP = 10

type Status string

const (
	Initializing Status = "initializing"
	Active       Status = "active"
	Eliminated   Status = "eliminated"
	Finished     Status = "finished"
)

func (s *State) Transition(to Status) error {
	if (s.status == Initializing && to == Active) ||
		(s.status == Active && (to == Eliminated || to == Finished)) ||
		(s.status == Eliminated && to == Finished) {
		s.status = to
		return nil
	}
	return ErrInvalid
}

var (
	ErrInvalid  = errors.New("invalid player state")
	ErrNotFound = errors.New("character not found")
)

type Attributes struct {
	Population population.Counts
	Power      power.Totals
}

// State uses copy-on-write for roster edits. Returning a value cannot expose
// the authoritative roster or allow changing the locked profession.
type State struct {
	owner      string
	status     Status
	hp         int
	maxHP      int
	defense    power.Points
	preset     loadout.Locked
	serial     uint64
	roster     []character.Instance
	attributes Attributes
	imported   map[string]character.Instance
}

func (s State) OwnerID() string              { return s.owner }
func (s State) Status() Status               { return s.status }
func (s State) BaseHP() int                  { return s.hp }
func (s State) Loadout() loadout.Locked      { return s.preset }
func (s State) Roster() []character.Instance { return cloneRoster(s.roster) }
func (s State) Attributes() Attributes       { return s.attributes }
func (s State) GlobalPassives() []string     { return character.GlobalPassives(s.preset.Hero(), s.roster) }

// Snapshot excludes derived values. Serial survives removal of the newest ID.
type Snapshot struct {
	OwnerID   string
	Status    Status
	BaseHP    int
	MaxHP     int
	Defense   power.Points
	Templates []character.Template
	Serial    uint64
	Roster    []character.Instance
	Imported  map[string]character.Instance `json:",omitempty"`
}

func (s State) Snapshot() Snapshot {
	return Snapshot{s.owner, s.status, s.hp, s.maxHP, s.defense, s.preset.Templates(), s.serial, s.Roster(), cloneImports(s.imported)}
}

func cloneRoster(roster []character.Instance) []character.Instance {
	out := slices.Clone(roster)
	for j, c := range out {
		out[j] = c.Clone()
	}
	return out
}
