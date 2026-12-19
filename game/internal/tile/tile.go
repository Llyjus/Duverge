package tile

import "game/internal/character"

type Position struct{ X, Y int }

func (p Position) Distance(q Position) int {
	return max(p.X, q.X) - min(p.X, q.X) + max(p.Y, q.Y) - min(p.Y, q.Y)
}

type Terrain string

const (
	Plains Terrain = "plains"
	Hills  Terrain = "hills"
	Water  Terrain = "water"
)

func (t Terrain) Valid() bool { return t == Plains || t == Hills || t == Water }

type Building string

const Base Building = "base"

type Deposit struct {
	OriginOre, CrystalOre int64
}
type Worker struct {
	OwnerID, CharacterID string
	Profession           character.Profession
	WaterBound           bool
}
type CropKind string

const (
	Berry       CropKind = "berry"
	Wheat       CropKind = "wheat"
	ExoticFruit CropKind = "exotic_fruit"
)

func (k CropKind) Percent() int {
	switch k {
	case Wheat:
		return 200
	case ExoticFruit:
		return 400
	}
	return 100
}

type Tile struct {
	Crop         CropKind `json:",omitempty"`
	Terrain      Terrain
	WaterKind    WaterKind `json:",omitempty"`
	Building     Building
	InfiniteCrop bool
	Mine         Deposit
	Occupant     Worker
}

type WaterKind string

const (
	Fresh WaterKind = "fresh"
	Sea   WaterKind = "sea"
)

// Kind treats untyped water in legacy maps as fresh.
func (t Tile) Kind() WaterKind {
	if t.Terrain != Water {
		return ""
	}
	if t.WaterKind == "" {
		return Fresh
	}
	return t.WaterKind
}
func (t Tile) IsFreshWater() bool { return t.Kind() == Fresh }
func (t Tile) ValidWaterKind() bool {
	return t.WaterKind == "" || t.Terrain == Water && (t.WaterKind == Fresh || t.WaterKind == Sea)
}
