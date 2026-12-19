// Package event selects caller-supplied definitions without scheduling events
// or applying effects. An empty registry never selects anything.
package event

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"game/internal/tile"
)

type Trigger string

const (
	Exploration Trigger = "exploration"
	Production  Trigger = "production"
	MapTheme    Trigger = "map_theme"
	Technology  Trigger = "technology"
	ManaStone   Trigger = "mana_stone"
	Character   Trigger = "character"
	BattleEnd   Trigger = "battle_end"
	Timer       Trigger = "timer"
)

type Visibility string

const (
	Private Visibility = "private"
	Global  Visibility = "global"
)

type Context struct {
	Trigger  Trigger
	User     string
	Position tile.Position
	At       time.Time
	Source   string
}

// Condition must be pure and safe for concurrent calls. Use Context.At for time.
type Condition func(Context) bool

type Choice struct {
	ID      string
	Effects []string
}

type Definition struct {
	ID                 string
	Trigger            Trigger
	Weight             uint64
	Duration, Cooldown time.Duration
	Stackable          bool
	Visibility         Visibility
	Conditions         []Condition
	Effects            []string
	Choices            []Choice
}

func (d Definition) Eligible(ctx Context) bool {
	if d.Trigger != ctx.Trigger {
		return false
	}
	for _, test := range d.Conditions {
		if test == nil || !test(ctx) {
			return false
		}
	}
	return true
}

func (d Definition) clone() Definition {
	d.Conditions = slices.Clone(d.Conditions)
	d.Effects = slices.Clone(d.Effects)
	d.Choices = slices.Clone(d.Choices)
	for i := range d.Choices {
		d.Choices[i].Effects = slices.Clone(d.Choices[i].Effects)
	}
	return d
}

func validEffects(ids []string) bool {
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return false
		}
	}
	return true
}

func (d Definition) Validate() error {
	switch d.Trigger {
	case Exploration, Production, MapTheme, Technology, ManaStone, Character, BattleEnd, Timer:
	default:
		return fmt.Errorf("unknown trigger %q", d.Trigger)
	}
	if strings.TrimSpace(d.ID) == "" || d.Weight == 0 || d.Duration < 0 || d.Cooldown < 0 {
		return fmt.Errorf("invalid event ID, weight or timing")
	}
	if d.Visibility != Private && d.Visibility != Global {
		return fmt.Errorf("unknown visibility %q", d.Visibility)
	}
	for _, test := range d.Conditions {
		if test == nil {
			return fmt.Errorf("nil condition")
		}
	}
	if !validEffects(d.Effects) {
		return fmt.Errorf("blank effect ID")
	}
	seen := make(map[string]bool)
	for _, choice := range d.Choices {
		if strings.TrimSpace(choice.ID) == "" || seen[choice.ID] || !validEffects(choice.Effects) {
			return fmt.Errorf("invalid or duplicate choice %q", choice.ID)
		}
		seen[choice.ID] = true
	}
	return nil
}

// Registry owns a snapshot of definitions in canonical ID order.
type Registry struct{ defs []Definition }

func NewRegistry(defs ...Definition) (*Registry, error) {
	r := &Registry{defs: make([]Definition, len(defs))}
	totals := make(map[Trigger]uint64)
	for i, d := range defs {
		if err := d.Validate(); err != nil {
			return nil, fmt.Errorf("event %q: %w", d.ID, err)
		}
		if ^uint64(0)-totals[d.Trigger] < d.Weight {
			return nil, fmt.Errorf("weight overflow for %q", d.Trigger)
		}
		totals[d.Trigger] += d.Weight
		r.defs[i] = d.clone()
	}
	slices.SortFunc(r.defs, func(a, b Definition) int { return strings.Compare(a.ID, b.ID) })
	for i := 1; i < len(r.defs); i++ {
		if r.defs[i].ID == r.defs[i-1].ID {
			return nil, fmt.Errorf("duplicate event %q", r.defs[i].ID)
		}
	}
	return r, nil
}

func (r *Registry) Lookup(id string) (Definition, bool) {
	i, ok := slices.BinarySearchFunc(r.defs, id, func(d Definition, key string) int { return strings.Compare(d.ID, key) })
	if !ok {
		return Definition{}, false
	}
	return r.defs[i].clone(), true
}

// Select uses relative weights among eligible definitions. Callers control
// draw timing, cooldowns and stacking. No mutable random state is shared.
func (r *Registry) Select(ctx Context, seed, index uint64) (Definition, bool) {
	var candidates []*Definition
	var total uint64
	for i := range r.defs {
		d := &r.defs[i]
		if d.Eligible(ctx) {
			candidates = append(candidates, d)
			total += d.Weight
		}
	}
	if total == 0 {
		return Definition{}, false
	}
	ticket := rand.New(rand.NewPCG(seed, index)).Uint64N(total)
	for _, d := range candidates {
		if ticket < d.Weight {
			return d.clone(), true
		}
		ticket -= d.Weight
	}
	panic("event weight invariant violated")
}
