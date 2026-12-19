// Package technology records paid upgrades and their resource costs.
package technology

import (
	"errors"
	"game/internal/economy"
	"maps"
	"slices"
	"time"
)

type State struct {
	Catalysts map[string]string `json:"catalysts,omitempty"`
	Mutations []Mutation        `json:"mutations,omitempty"`
	Level     int               `json:"level"`
	History   []Upgrade         `json:"history"`
}
type Upgrade struct {
	CatalystID string    `json:"catalyst_id,omitempty"`
	Source     string    `json:"catalyst_source,omitempty"`
	Special    string    `json:"special_technology,omitempty"`
	BaseEffect string    `json:"level_effect,omitempty"`
	Level      int       `json:"level"`
	Material   string    `json:"material"`
	At         time.Time `json:"at"`
}

var ErrInvalid = errors.New("invalid technology upgrade")

var costs = [...]struct {
	origin, crystal int64
	material        string
	core            economy.ID
}{
	1: {30, 0, "", 0},
	2: {30, 15, "tier1_core", economy.Tier1Core},
	3: {60, 30, "tier2_core", economy.Tier2Core},
	4: {60, 30, "tier3_core", economy.Tier3Core},
}

func (s State) Clone() State {
	s.History = slices.Clone(s.History)
	s.Catalysts = maps.Clone(s.Catalysts)
	s.Mutations = slices.Clone(s.Mutations)
	return s
}

func (s State) Valid() bool {
	if s.Level != len(s.History) || s.Level >= len(costs) {
		return false
	}
	previous := time.Unix(0, 0)
	for i, u := range s.History {
		if u.Level != i+1 || !u.At.After(time.Unix(0, 0)) || u.At.Before(previous) {
			return false
		}
		if u.Material != costs[u.Level].material && !(u.Level > 1 && u.Material == "mana_stone") {
			return false
		}
		previous = u.At
	}
	return validExtensions(s) && validMutations(s)
}

// Advance charges only the selected material and leaves both inputs untouched.
func (s State) Advance(stock economy.Inventory, level int, material string, at time.Time) (State, economy.Inventory, error) {
	if !s.Valid() || !stock.Valid() || level != s.Level+1 {
		return s, stock, ErrInvalid
	}
	next := s.Clone()
	next.Level = level
	next.History = append(next.History, Upgrade{Level: level, Material: material, At: at})
	if !next.Valid() {
		return s, stock, ErrInvalid
	}
	cost := costs[level]
	items := []economy.Amount{{Resource: economy.OriginOre, Quantity: cost.origin}}
	if cost.core != 0 {
		if material == "mana_stone" {
			cost.core = economy.ManaStone
		}
		items = append(items, economy.Amount{Resource: economy.CrystalOre, Quantity: cost.crystal}, economy.Amount{Resource: cost.core, Quantity: 1})
	}
	if err := stock.SpendBatch(items...); err != nil {
		return s, stock, err
	}
	return next, stock, nil
}
