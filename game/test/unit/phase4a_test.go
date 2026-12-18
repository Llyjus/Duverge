package instance_test

import (
	"game/internal/character"
	"game/internal/tile"
	"game/internal/world"
	"testing"
)

func TestPhase4ARiver(t *testing.T) {
	m := &world.Map{Config: world.Config{Width: 3, Height: 1}, Tiles: []tile.Tile{{Terrain: tile.Plains}, {Terrain: tile.Water}, {Terrain: tile.Hills}}}
	p := &m.Permissions
	canCross := func(id string) bool {
		dist := m.Reachable(id, tile.Position{}, 2)
		if dist[tile.Position{X: 1}] != 1 {
			t.Fatal("missing terminal water")
		}
		return dist[tile.Position{X: 2}] == 2
	}
	if !p.CanScout("a", tile.Water) || !p.CanUse("a", tile.Water) || canCross("a") {
		t.Fatal("default water")
	}
	p.GrantRiverCrossing("a", "hero")
	p.GrantRiverCrossing("a", "tech")
	p.RevokeRiverCrossing("a", "tech")
	if !canCross("a") || canCross("b") {
		t.Fatal("wrong permission scope")
	}
	clone := m.Clone()
	p.RevokeRiverCrossing("a", "hero")
	if canCross("a") || !clone.Permissions.CanTraverse("a", tile.Water) {
		t.Fatal("revocation or clone")
	}
}
func TestPhase4AAssignment(t *testing.T) {
	m, err := world.Generate(42, world.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var water []tile.Position
	var crop tile.Position
	for i, v := range m.Tiles {
		pos := tile.Position{X: i % m.Config.Width, Y: i / m.Config.Width}
		if v.IsFreshWater() {
			water = append(water, pos)
		}
		if v.InfiniteCrop {
			crop = pos
		}
	}
	templates := character.DefaultTemplates()
	a := character.Instance{ID: "a:1", OwnerID: "a", Template: templates[1], Status: character.Idle}
	if m.Assign(water[0], a) == nil || m.Assign(crop, a) == nil {
		t.Fatal("military assigned")
	}
	a.Template = templates[6]
	b := a
	b.ID = "a:2"
	if m.Assign(m.Bases[0], a) == nil || m.Assign(crop, a) != nil || m.Assign(crop, b) == nil || m.Recall(crop, a.ID) != nil {
		t.Fatal("occupancy")
	}
	m.Permissions.GrantRiverCrossing("a", "grant")
	if m.Assign(water[0], a) != nil {
		t.Fatal("water")
	}
	m.Permissions.RevokeRiverCrossing("a", "grant")
	if m.Recall(water[0], a.ID) == nil || m.Assign(crop, a) == nil || m.Assign(water[1], b) == nil || m.Validate() != nil {
		t.Fatal("lost permanent binding")
	}
	pos, worker, ok := m.WaterWorker(a.OwnerID)
	if !ok || pos != water[0] || !worker.WaterBound || worker.CharacterID != a.ID {
		t.Fatal("worker disappeared")
	}
	m.Tiles[water[1].Y*m.Config.Width+water[1].X].Occupant = worker
	if m.Validate() == nil {
		t.Fatal("duplicate worker")
	}
}
func TestPhase4AInvalid(t *testing.T) {
	c := world.DefaultConfig()
	c.Width = 10
	if m, err := world.Generate(0, c); err == nil || m != nil {
		t.Fatal("undersized map")
	}
	m, err := world.Generate(0, world.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range m.Neighbors(m.Bases[0]) {
		m.Tiles[p.Y*m.Config.Width+p.X] = tile.Tile{Terrain: tile.Water}
	}
	if m.Validate() == nil {
		t.Fatal("surrounded base")
	}
}
