package instance_test

import (
	"game/internal/tile"
	"game/internal/world"
	"testing"
)

func TestBalancedBoard(t *testing.T) {
	for seed := int64(0); seed < 256; seed++ {
		m, err := world.Generate(seed, world.DefaultConfig())
		if err != nil {
			t.Fatal(seed, err)
		}
		reachable := m.Reachable("a", m.Bases[0], 441)
		var crops [3]int
		var local [4][2]int
		var zones [5][2]int
		for n, c := range m.Tiles {
			if c.Terrain == tile.Hills {
				t.Fatal(seed, n, "hill")
			}
			if !c.InfiniteCrop && c.Mine == (tile.Deposit{}) {
				continue
			}
			x, y := n%21, n/21
			p := tile.Position{X: x, Y: y}
			if _, ok := reachable[p]; !ok || c.Terrain != tile.Plains || c.Building != "" {
				t.Fatal(seed, n, "invalid site")
			}
			if c.InfiniteCrop {
				if c.Mine != (tile.Deposit{}) {
					t.Fatal("overlap")
				}
				switch c.Crop {
				case tile.Berry:
					crops[0]++
				case tile.Wheat:
					crops[1]++
				case tile.ExoticFruit:
					crops[2]++
				default:
					t.Fatal(c)
				}
				continue
			}
			kind := 0
			if c.Mine.CrystalOre == 30 {
				kind = 1
			}
			if c.Mine.OriginOre+c.Mine.CrystalOre != 30 {
				t.Fatal(c)
			}
			near := false
			for j, b := range m.Bases {
				d := p.Distance(b)
				if d > 5 {
					continue
				}
				if kind != 0 {
					t.Fatal(seed, "local crystal")
				}
				if d == 5 {
					local[j][1]++
				} else {
					local[j][0]++
				}
				near = true
			}
			if near {
				continue
			}
			switch {
			case x >= 7 && x <= 13 && y >= 7 && y <= 13:
				zones[4][kind]++
			case x >= 9 && x <= 11 && y < 7:
				zones[0][kind]++
			case x >= 9 && x <= 11 && y > 13:
				zones[1][kind]++
			case y >= 9 && y <= 11 && x < 7:
				zones[2][kind]++
			case y >= 9 && y <= 11 && x > 13:
				zones[3][kind]++
			default:
				t.Fatal(seed, p)
			}
		}
		if crops != [3]int{20, 16, 2} || zones[4] != [2]int{4, 2} {
			t.Fatal(seed, crops, zones)
		}
		for j, v := range local {
			if v != [2]int{1, 1} || zones[j] != [2]int{1, 1} {
				t.Fatal(seed, local, zones)
			}
		}
	}
}
