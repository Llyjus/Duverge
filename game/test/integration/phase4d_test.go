package instance_test

import (
	"encoding/json"
	"game/internal/character"
	"game/internal/fog"
	"game/internal/loadout"
	"game/internal/player"
	"game/internal/tile"
	"game/internal/world"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPhase4DSeedCompatibility(t *testing.T) {
	cfg := world.DefaultConfig()
	if cfg.SeaPercent != 50 {
		t.Fatal(cfg)
	}
	for _, n := range []int{-1, 101} {
		cfg.SeaPercent = n
		if cfg.Valid() {
			t.Fatal(n)
		}
	}
	for seed := int64(-10); seed < 10; seed++ {
		cfg.SeaPercent = 0
		old, err := world.Generate(seed, cfg)
		if err != nil {
			t.Fatal(err)
		}
		cfg.SeaPercent = 100
		b, err := world.Generate(seed, cfg)
		if err != nil {
			t.Fatal(err)
		}
		fresh := 0
		for i, v := range b.Tiles {
			if v.IsFreshWater() {
				fresh++
			}
			if v.Terrain == tile.Water && !old.Tiles[i].IsFreshWater() {
				t.Fatal(i)
			}
			b.Tiles[i].WaterKind = ""
		}
		b.Config.SeaPercent = 0
		if fresh != 4 || !reflect.DeepEqual(old, b) {
			t.Fatal(seed, fresh)
		}
	}
}

func TestPhase4DSharedWater(t *testing.T) {
	b, err := world.Generate(42, world.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var fresh, sea, mine tile.Position
	for i, v := range b.Tiles {
		p := tile.Position{X: i % b.Config.Width, Y: i / b.Config.Width}
		switch {
		case v.IsFreshWater():
			fresh = p
		case v.Kind() == tile.Sea:
			sea = p
		case v.Mine.OriginOre > 0:
			mine = p
		}
	}
	templates := character.DefaultTemplates()
	templates[6].PassiveIDs = []string{"test"}
	locked, err := loadout.FromTemplates(templates)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"a", "b"} {
		p, err := player.New(owner, locked)
		if err != nil {
			t.Fatal(err)
		}
		c, err := p.Add(character.Production, 1)
		productionOK(t, err)
		if b.Assign(sea, c) == nil || b.Assign(fresh, c) != nil || b.Recall(fresh, c.ID) == nil || b.Assign(mine, c) == nil || b.Validate() != nil {
			t.Fatal(owner)
		}
		before := p.Attributes().Population
		if p.SetStatus(c.ID, character.Trapped) != nil || before != p.Attributes().Population || !slices.Contains(p.GlobalPassives(), "test") {
			t.Fatal(owner)
		}
		restored, err := player.Restore(p.Snapshot())
		if err != nil || restored.Roster()[0].Status != character.Trapped {
			t.Fatal(owner, err)
		}
	}
	clone := b.Clone()
	clone.WaterWorkers["a"] = clone.WaterWorkers["b"]
	if clone.Validate() == nil || b.Validate() != nil {
		t.Fatal("corrupt clone")
	}
	data, err := json.Marshal(b)
	var saved world.Map
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Validate() != nil || !reflect.DeepEqual(b, &saved) {
		t.Fatal("map checkpoint")
	}
}

func TestPhase4DWaterKnowledge(t *testing.T) {
	b, err := world.Generate(42, world.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	base := b.Bases[0]
	f, err := fog.New(b, "user", base)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Frontier(b)[0]
	i := p.Y*b.Config.Width + p.X
	b.Tiles[i] = tile.Tile{Terrain: tile.Water, WaterKind: tile.Sea}
	contains := func(f *fog.Fog, key string) bool {
		data, err := json.Marshal(f.Tiles(b))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(data), key)
	}
	if contains(f, "water_kind") || f.Discover(b, p) != nil || !contains(f, `"water_kind":"sea"`) {
		t.Fatal("discovery")
	}
	b.Tiles[i].WaterKind = ""
	if !contains(f, `"water_kind":"sea"`) {
		t.Fatal("live data in history")
	}
	saved := f.Snapshot()
	v := saved.History[i]
	v.WaterKind = ""
	saved.History[i] = v
	legacy, err := fog.Restore(b, "user", base, saved)
	if err != nil || !contains(legacy, `"water_kind":"fresh"`) {
		t.Fatal("legacy history", err)
	}
	if f.Scout(b, p) != nil || !contains(f, `"water_kind":"fresh"`) || f.Hide(b, p) != nil || contains(f, "water_kind") {
		t.Fatal("scout/hide")
	}
}
