package instance_test

import (
	"encoding/json"
	"game/internal/maptheme"
	"game/internal/tile"
	"game/internal/world"
	"reflect"
	"testing"
)

func TestPhase4ASeeds(t *testing.T) {
	themes := map[maptheme.ID]bool{}
	for seed := int64(-128); seed < 128; seed++ {
		c := world.DefaultConfig()
		if seed%2 == 0 {
			c.Width, c.Height, c.ResourceRadius = 11, 14, 1
		}
		m, err := world.Generate(seed, c)
		if err != nil {
			t.Fatal(seed, err)
		}
		other, err := world.Generate(seed, c)
		if err != nil || !reflect.DeepEqual(m, other) || m.Theme.Chinese() == "" {
			t.Fatal(seed, "replay")
		}
		themes[m.Theme] = true
		if len(m.Tiles) != c.Width*c.Height || len(m.Neighbors(tile.Position{})) != 2 {
			t.Fatal(seed, "shape")
		}
		for i, p := range m.Bases {
			for _, q := range m.Bases[:i] {
				if p.Distance(q) < 8 {
					t.Fatal(seed, "spacing")
				}
			}
			var crop, water, origin, crystal bool
			for q, d := range m.Reachable("a", p, c.ResourceRadius) {
				v, _ := m.At(q)
				crop = crop || d == 1 && v.InfiniteCrop
				water = water || v.IsFreshWater()
				origin = origin || v.Mine.OriginOre == c.OriginOre
				crystal = crystal || v.Mine.CrystalOre == c.CrystalOre
			}
			if !crop || !water || !origin || crystal != (c.Width != 21) {
				t.Fatal(seed, p, "missing resources")
			}
		}
		m.Permissions.GrantRiverCrossing("a", "tech")
		data, err := json.Marshal(m)
		var restored world.Map
		if err != nil || json.Unmarshal(data, &restored) != nil || restored.Validate() != nil || !reflect.DeepEqual(m, &restored) {
			t.Fatal(seed, "restore")
		}
	}
	if len(themes) != len(maptheme.All()) {
		t.Fatal(themes)
	}
}
