package instance_test

import (
	"game/internal/event"
	"testing"
	"time"
)

type testEffectProvider struct{}

func (testEffectProvider) ResolveEffects(_ event.Context, instanceID string, effectIDs []string, choiceID string) (event.EffectPlan, error) {
	return event.EffectPlan{{
		Key:  event.EffectKey{InstanceID: instanceID, EffectID: effectIDs[0]},
		Kind: event.EffectScoutingSpeed, Target: choiceID, Duration: time.Minute,
	}}, nil
}

func TestTemporaryEffectOwnership(t *testing.T) {
	var provider event.EffectProvider = testEffectProvider{}
	active := map[event.EffectKey]event.Effect{}
	for _, id := range []string{"a", "b"} {
		plan, err := provider.ResolveEffects(event.Context{}, id, []string{"shared"}, "route")
		if err != nil || !plan.Valid(id) {
			t.Fatalf("invalid plan for %s: %v", id, err)
		}
		for _, e := range plan {
			active[e.Key] = e
		}
	}
	delete(active, event.EffectKey{InstanceID: "a", EffectID: "shared"})
	remaining := active[event.EffectKey{InstanceID: "b", EffectID: "shared"}]
	if len(active) != 1 || remaining.Target != "route" || remaining.Duration != time.Minute {
		t.Fatal("removing one event affected the other")
	}
}
func TestResolveChoiceWithoutApplying(t *testing.T) {
	d := event.Definition{ID: "test", Trigger: event.Exploration, Visibility: event.Private, Weight: 1, Choices: []event.Choice{{ID: "route", Effects: []string{"scout"}}}}
	ctx := event.Context{Trigger: event.Exploration}
	for _, bad := range []string{"", "other"} {
		if _, err := d.ResolvePlan(testEffectProvider{}, ctx, "e1", bad); err == nil {
			t.Fatal("accepted unknown choice")
		}
	}
	plan, err := d.ResolvePlan(testEffectProvider{}, ctx, "e1", "route")
	if err != nil || len(plan) != 1 || plan[0].Key.EffectID != "scout" {
		t.Fatal(plan, err)
	}
}
