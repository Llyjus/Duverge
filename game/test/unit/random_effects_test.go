package instance_test

import (
	"game/internal/event"
	"testing"
)

func TestEffectPlanValidation(t *testing.T) {
	e := event.Effect{Key: event.EffectKey{InstanceID: "a", EffectID: "x"}, Kind: event.EffectResource}
	for _, kind := range []event.EffectKind{
		event.EffectResource, event.EffectProductionEfficiency, event.EffectRecruitmentInterval,
		event.EffectFoodUpkeep, event.EffectScoutingSpeed, event.EffectMilitaryPower,
		event.EffectTile, event.EffectIntel, event.EffectCharacter, event.EffectCatalyst,
	} {
		e.Kind = kind
		if !(event.EffectPlan{e}).Valid("a") {
			t.Errorf("rejected %q", kind)
		}
	}
	if (event.EffectPlan{e, e}).Valid("a") || (event.EffectPlan{e}).Valid("b") {
		t.Fatal("accepted duplicate or foreign key")
	}
	for name, change := range map[string]func(*event.Effect){
		"unknown":  func(e *event.Effect) { e.Kind = "unknown" },
		"missing":  func(e *event.Effect) { e.Key.EffectID = "" },
		"target":   func(e *event.Effect) { e.Target = " " },
		"duration": func(e *event.Effect) { e.Duration = -1 },
	} {
		bad := e
		change(&bad)
		if (event.EffectPlan{bad}).Valid("a") {
			t.Errorf("accepted %s", name)
		}
	}
}
