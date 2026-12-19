// Package visibility combines independent, revocable grants for a directed pair.
package visibility

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

type Mask uint64

const (
	Food Mask = 1 << iota
	OriginOre
	CrystalOre
	Tier1Core
	Tier2Core
	Tier3Core
	ManaStone
	Recruitment
	MilitaryPopulation
	ProductionPopulation
	ExplorationPopulation
	MilitaryPower
	ProductionPower
	ExplorationPower
	Preset
	Characters
	Technology
	BaseHP
	WaterStatus
	Famine
	FoodDebt
	FoodConsumption
	FoodProduction
	OreProduction
	WorkerAssignments
	WorkerEfficiency
	All = WorkerEfficiency*2 - 1
)

type Kind string

const (
	Hero        Kind = "hero"
	Character   Kind = "character"
	Tech        Kind = "technology"
	Exploration Kind = "exploration"
	Diplomacy   Kind = "diplomacy"
	Event       Kind = "event"
	System      Kind = "system"
)

type Source struct {
	Kind Kind
	ID   string
}
type Grant struct {
	Viewer, Target string
	Source         Source
	Fields         Mask
	Expires        time.Time
}

func (g Grant) Valid() bool {
	switch g.Source.Kind {
	case Hero, Character, Tech, Exploration, Diplomacy, Event, System:
	default:
		return false
	}
	return g.Viewer != "" && g.Target != "" && g.Viewer != g.Target && strings.TrimSpace(g.Source.ID) != "" && utf8.ValidString(g.Source.ID) && g.Fields != 0 && g.Fields & ^All == 0
}
func (g Grant) Key() string {
	data, _ := json.Marshal([4]string{g.Viewer, g.Target, string(g.Source.Kind), g.Source.ID})
	return string(data)
}

type Grants map[string]Grant

func (gs Grants) Allowed(viewer, target string, now time.Time) Mask {
	if viewer == "" || target == "" {
		return 0
	}
	if viewer == target {
		return All
	}
	var out Mask
	for _, g := range gs {
		if g.Viewer == viewer && g.Target == target && (g.Expires.IsZero() || now.Before(g.Expires)) {
			out |= g.Fields
		}
	}
	return out &^ BaseHP
}
