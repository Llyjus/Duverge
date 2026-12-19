// Package resourceevent makes deterministic choices for timed map rewards.
package resourceevent

import (
	"math/rand/v2"
	"slices"
	"time"

	"game/internal/economy"
	"game/internal/tile"
	"game/internal/world"
)

type Event struct {
	At       time.Duration
	Size     int
	Resource economy.ID
}

// Schedule uses a zero-based sequence number and elapsed game time.
func Schedule(index uint64) Event {
	switch {
	case index < 4:
		return Event{time.Duration(index+1) * 3 * time.Minute, 4, economy.Tier1Core}
	case index < 6:
		return Event{time.Duration(index+1) * 3 * time.Minute, 5, economy.Tier2Core}
	case index == 6:
		return Event{20 * time.Minute, 6, economy.Tier3Core}
	default:
		const interval = 5 * time.Minute
		if index-2 > uint64((1<<63-1)/interval) {
			return Event{1<<63 - 1, 7, economy.ManaStone}
		}
		return Event{time.Duration(index-2) * interval, 7, economy.ManaStone}
	}
}

// Winner draws once per distinct user, independently of map selection.
func Winner(seed int64, index uint64, users []string) string {
	ids := slices.Clone(users)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > 0 && ids[0] == "" {
		ids = ids[1:]
	}
	if len(ids) == 0 {
		return ""
	}
	rng := rand.New(rand.NewPCG(uint64(seed)^0x77696e6e6572, index))
	return ids[rng.IntN(len(ids))]
}

// eligible floods land once from all bases. Occupied land still carries paths.
func eligible(b *world.Map, occupied map[int]economy.ID) []bool {
	w := b.Config.Width
	seen := make([]bool, len(b.Tiles))
	queue := make([]int, 0, len(seen))
	visit := func(i int) {
		if !seen[i] && (b.Tiles[i].Terrain == tile.Plains || b.Tiles[i].Terrain == tile.Hills) {
			seen[i] = true
			queue = append(queue, i)
		}
	}
	for _, p := range b.ActiveBases() {
		visit(p.Y*w + p.X)
	}
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		if i >= w {
			visit(i - w)
		}
		if i+w < len(seen) {
			visit(i + w)
		}
		if i%w > 0 {
			visit(i - 1)
		}
		if i%w < w-1 {
			visit(i + 1)
		}
	}
	for _, i := range queue {
		t := b.Tiles[i]
		_, taken := occupied[i]
		seen[i] = !taken && t.Building == "" && !t.InfiniteCrop && t.Mine == (tile.Deposit{}) && t.Occupant == (tile.Worker{})
	}
	return seen
}

// Select samples legal squares uniformly, then samples within the chosen square.
// A summed-area table keeps each square check constant time.
func Select(b *world.Map, seed int64, index uint64, occupied map[int]economy.ID) (region []tile.Position, cell tile.Position, ok bool) {
	if b == nil {
		return
	}
	w, h := b.Config.Width, b.Config.Height
	size := Schedule(index).Size
	if w < size || h < size || w > 1024 || h > 1024 || len(b.Tiles) != w*h {
		return
	}
	for _, p := range b.ActiveBases() {
		if _, valid := b.At(p); !valid {
			return
		}
	}
	free := eligible(b, occupied)
	stride := w + 1
	sums := make([]int, stride*(h+1))
	for y := range h {
		row := 0
		for x := range w {
			if free[y*w+x] {
				row++
			}
			i := y*stride + x + 1
			sums[i+stride] = sums[i] + row
		}
	}
	rng := rand.New(rand.NewPCG(uint64(seed)^0x726567696f6e, index))
	var origin tile.Position
	count := 0
	for y := 0; y <= h-size; y++ {
	candidate:
		for x := 0; x <= w-size; x++ {
			i := y*stride + x
			j := i + size*stride
			if sums[j+size]-sums[j] == sums[i+size]-sums[i] {
				continue
			}
			for _, p := range b.ActiveBases() {
				if p.X >= x && p.X < x+size && p.Y >= y && p.Y < y+size {
					continue candidate
				}
			}
			count++
			if rng.IntN(count) == 0 {
				origin = tile.Position{X: x, Y: y}
			}
		}
	}
	if count == 0 {
		return
	}
	region = make([]tile.Position, 0, size*size)
	count = 0
	for y := origin.Y; y < origin.Y+size; y++ {
		for x := origin.X; x < origin.X+size; x++ {
			p := tile.Position{X: x, Y: y}
			region = append(region, p)
			if free[y*w+x] {
				count++
				if rng.IntN(count) == 0 {
					cell = p
				}
			}
		}
	}
	return region, cell, true
}
