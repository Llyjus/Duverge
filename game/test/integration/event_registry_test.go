package instance_test

import (
	"game/internal/event"
	"game/internal/tile"
	"testing"
	"time"
)

func TestEventRegistryReplay(t *testing.T) {
	ctx := event.Context{Trigger: event.Exploration, User: "u", Position: tile.Position{X: 1, Y: 2}, At: time.Unix(42, 0), Source: "s"}
	a := event.Definition{ID: "a", Weight: 1, Trigger: ctx.Trigger, Visibility: event.Private, Conditions: []event.Condition{
		func(c event.Context) bool { return c.Position == ctx.Position && c.User == ctx.User },
		func(c event.Context) bool { return c.At.Equal(ctx.At) && c.Source == ctx.Source },
	}}
	b := a
	b.ID = "b"
	b.Weight = 3
	other := a
	other.ID = "c"
	other.Trigger = event.Production
	r, err := event.NewRegistry(a, b, other)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := event.NewRegistry(other, b, a)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	changed := false
	for i := range uint64(4096) {
		got, ok := r.Select(ctx, 42, i)
		again, found := replay.Select(ctx, 42, i)
		if !ok || !found || got.ID != again.ID {
			t.Fatalf("draw %d failed replay", i)
		}
		alt, _ := r.Select(ctx, 43, i)
		changed = changed || alt.ID != got.ID
		counts[got.ID]++
	}
	if !changed || len(counts) != 2 || counts["a"] < 900 || counts["a"] > 1150 || counts["b"] == 0 {
		t.Fatalf("unexpected draws %v", counts)
	}
	for _, change := range []func(*event.Context){
		func(c *event.Context) { c.User = "" },
		func(c *event.Context) { c.Source = "" },
		func(c *event.Context) { c.Trigger = event.Timer },
	} {
		bad := ctx
		change(&bad)
		if _, ok := r.Select(bad, 42, 0); ok {
			t.Fatal("ineligible draw")
		}
	}
}
