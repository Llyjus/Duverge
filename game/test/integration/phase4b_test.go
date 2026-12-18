package instance_test

import (
	"encoding/json"
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/world"
	"reflect"
	"strings"
	"testing"
)

func TestPhase4BIndependentMaps(t *testing.T) {
	for seed := int64(0); seed < 20; seed++ {
		b, err := world.Generate(seed, world.DefaultConfig())
		if err != nil {
			t.Fatal(err)
		}
		for i, base := range b.Bases {
			user := []string{"a", "b", "c", "d"}[i]
			f, err := fog.New(b, user, base)
			if err != nil {
				t.Fatal(err)
			}
			views := f.Tiles(b)
			if len(views) != 2 {
				t.Fatal("spawn count", views)
			}
			for _, v := range views {
				q := tile.Position{X: v.X, Y: v.Y}
				p, ok := f.Absolute(q)
				r, valid := f.Relative(p)
				if !ok || !valid || q != r || !f.CanUse(b, p) || v.Knowledge != fog.Scouted ||
					!(p == base && v.Building == tile.Base || p.Distance(base) == 1 && v.InfiniteCrop) {
					t.Fatal("spawn visibility", v)
				}
			}
			other := b.Bases[(i+1)%4]
			if f.Knowledge(other) != fog.Unknown || f.Discover(b, other) != nil || f.Scout(b, other) == nil {
				t.Fatal("opponent base")
			}
			data, err := json.Marshal(f.Snapshot())
			if err != nil || strings.Contains(string(data), "frontier") {
				t.Fatal("snapshot", err)
			}
			var s fog.Snapshot
			if err := json.Unmarshal(data, &s); err != nil {
				t.Fatal(err)
			}
			restored, err := fog.Restore(b, user, base, s)
			if err != nil || !reflect.DeepEqual(restored.Tiles(b), f.Tiles(b)) || !reflect.DeepEqual(restored.Frontier(b), f.Frontier(b)) {
				t.Fatal("restore", err)
			}
			for _, p := range restored.Frontier(b) {
				if restored.Scout(b, p) != nil || f.Knowledge(p) != fog.Unknown {
					t.Fatal("shared state")
				}
			}
			payload, err := json.Marshal(restored.Tiles(b))
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"user", "owner", "occupant", "seed", "character", "index", "base_id", "permissions"} {
				if strings.Contains(strings.ToLower(string(payload)), field) {
					t.Fatal(field)
				}
			}
		}
	}
}
