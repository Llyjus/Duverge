package trade_test

import (
	"game/internal/trade"
	"slices"
	"sort"
	"testing"
)

func TestAuctionRankTotalOrder(t *testing.T) {
	bidders := []string{"a", "b", "a:b", "a\x00b", "b:1", "guest", "竞价", "42"}
	order := func(seed int64, id string, round uint64) []string {
		ranked := slices.Clone(bidders)
		sort.Slice(ranked, func(i, j int) bool { return trade.Precedes(seed, id, round, ranked[i], ranked[j]) })
		for i, a := range ranked {
			for j, b := range ranked {
				if trade.Precedes(seed, id, round, a, b) != (i < j) {
					t.Fatalf("inconsistent order %q %q", a, b)
				}
			}
		}
		return ranked
	}
	base := order(-5, "auction", 3)
	for _, other := range [][]string{order(5, "auction", 3), order(-5, "auction2", 3), order(-5, "auction", 4)} {
		if slices.Equal(base, other) {
			t.Fatal("rank ignored auction context")
		}
	}
}
