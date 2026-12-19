package event

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type EffectKind string

const (
	EffectResource             EffectKind = "resource"
	EffectProductionEfficiency EffectKind = "production_efficiency"
	EffectRecruitmentInterval  EffectKind = "recruitment_interval"
	EffectFoodUpkeep           EffectKind = "food_upkeep"
	EffectScoutingSpeed        EffectKind = "scouting_speed"
	EffectMilitaryPower        EffectKind = "military_power"
	EffectTile                 EffectKind = "tile"
	EffectIntel                EffectKind = "intel"
	EffectCharacter            EffectKind = "character"
	EffectCatalyst             EffectKind = "catalyst"
)

// EffectProvider resolves opaque effect IDs and optional choice ID
// (empty if absent). Resolution must be deterministic and free of I/O,
// state or input mutation and callbacks into the match.
type EffectProvider interface {
	ResolveEffects(ctx Context, instanceID string, effectIDs []string, choiceID string) (EffectPlan, error)
}

// EffectKey identifies one contribution within a match. Expiration or
// cancellation removes only this key, even when other events share its kind.
type EffectKey struct {
	InstanceID string // event occurrence, not the definition
	EffectID   string
}

// Effect describes intent only. Target and amount use the provider's domain
// semantics. A positive duration denotes a temporary contribution.
type Effect struct {
	Key      EffectKey
	Kind     EffectKind
	Target   string
	Amount   int64
	Duration time.Duration
}

type EffectPlan []Effect

// Valid checks structure and ownership, leaving domain rules to consumers.
func (p EffectPlan) Valid(instanceID string) bool {
	if !validEventID(instanceID) {
		return false
	}
	seen := make(map[string]bool, len(p))
	for _, e := range p {
		id := e.Key.EffectID
		if e.Key.InstanceID != instanceID || !validEventID(id) || seen[id] || e.Duration < 0 || (e.Target != "" && !validEventID(e.Target)) {
			return false
		}
		seen[id] = true
		switch e.Kind {
		case EffectResource, EffectProductionEfficiency, EffectRecruitmentInterval, EffectFoodUpkeep, EffectScoutingSpeed, EffectMilitaryPower, EffectTile, EffectIntel, EffectCharacter, EffectCatalyst:
		default:
			return false
		}
	}
	return true
}

func validEventID(id string) bool {
	return id != "" && len(id) <= 128 && strings.TrimSpace(id) == id && utf8.ValidString(id)
}

// ResolvePlan validates a proposed choice against a definition before giving
// its effect IDs to a provider. Nothing is applied to live player state.
func (d Definition) ResolvePlan(p EffectProvider, c Context, instanceID, choiceID string) (EffectPlan, error) {
	if p == nil || !validEventID(instanceID) || d.Validate() != nil || !d.Eligible(c) {
		return nil, ErrInvalidPlan
	}
	ids := slices.Clone(d.Effects)
	if len(d.Choices) > 0 || choiceID != "" {
		index := slices.IndexFunc(d.Choices, func(o Choice) bool { return o.ID == choiceID })
		if index < 0 {
			return nil, ErrInvalidPlan
		}
		ids = append(ids, d.Choices[index].Effects...)
	}
	plan, err := p.ResolveEffects(c, instanceID, ids, choiceID)
	if err != nil {
		return nil, err
	}
	if !plan.Valid(instanceID) {
		return nil, ErrInvalidPlan
	}
	return slices.Clone(plan), nil
}

var ErrInvalidPlan = errors.New("invalid event effect plan or choice")
