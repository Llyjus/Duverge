package instance_test

import (
	"game/internal/event"
	"testing"
)

func TestEventRegistryValidation(t *testing.T) {
	base := event.Definition{ID: "a", Trigger: event.Timer, Visibility: event.Global, Weight: 1}
	for _, change := range []func(*event.Definition){
		func(d *event.Definition) { d.ID = " " },
		func(d *event.Definition) { d.Trigger = "unknown" },
		func(d *event.Definition) { d.Visibility = "" },
		func(d *event.Definition) { d.Weight = 0 },
		func(d *event.Definition) { d.Duration = -1 },
		func(d *event.Definition) { d.Cooldown = -1 },
		func(d *event.Definition) { d.Conditions = []event.Condition{nil} },
		func(d *event.Definition) { d.Effects = []string{""} },
		func(d *event.Definition) { d.Choices = []event.Choice{{ID: "x"}, {ID: "x"}} },
		func(d *event.Definition) { d.Choices = []event.Choice{{ID: "x", Effects: []string{" "}}} },
	} {
		d := base
		change(&d)
		if _, err := event.NewRegistry(d); err == nil {
			t.Fatalf("accepted %+v", d)
		}
	}
	if _, err := event.NewRegistry(base, base); err == nil {
		t.Fatal("duplicate ID")
	}
	big := base
	big.ID = "b"
	big.Weight = ^uint64(0)
	if _, err := event.NewRegistry(base, big); err == nil {
		t.Fatal("overflow")
	}
	big.Trigger = event.Character
	if _, err := event.NewRegistry(base, big); err != nil {
		t.Fatal(err)
	}
}

func TestEventRegistrySnapshot(t *testing.T) {
	r, err := event.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	ctx := event.Context{Trigger: event.Timer}
	if _, ok := r.Select(ctx, 1, 1); ok {
		t.Fatal("empty draw")
	}
	d := event.Definition{ID: "x", Weight: 1, Trigger: event.Timer, Visibility: event.Private, Effects: []string{"a"}, Choices: []event.Choice{{ID: "y", Effects: []string{"b"}}}, Conditions: []event.Condition{func(event.Context) bool { return true }}}
	r, err = event.NewRegistry(d)
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(d event.Definition) { d.Effects[0] = ""; d.Choices[0].Effects[0] = ""; d.Conditions[0] = nil }
	mutate(d)
	got, ok := r.Lookup("x")
	if !ok {
		t.Fatal("missing ID")
	}
	mutate(got)
	for range 2 {
		got, ok = r.Select(ctx, 1, 1)
		if !ok || got.Effects[0] != "a" || got.Choices[0].Effects[0] != "b" {
			t.Fatal("stored definition changed")
		}
		mutate(got)
	}
}
