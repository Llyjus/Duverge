package instance_test

import (
	"encoding/json"
	"game/internal/trade"
	"testing"
)

func TestSimultaneousAuctionBidReplay(t *testing.T) {
	type bid struct {
		User      string
		At, Price int64
	}
	bids := []bid{{"alice", 1000, 25}, {"bob", 1000, 25}, {"carol", 1000, 25}, {"dave", 1000, 25}}
	winner := func(events []bid) string {
		best := events[0]
		for _, b := range events[1:] {
			if b.At != best.At || b.Price != best.Price {
				t.Fatal("expected a simultaneous tie")
			}
			if trade.Precedes(19, "auction:2", 7, b.User, best.User) {
				best = b
			}
		}
		return best.User
	}
	const want = "dave" // Freeze this replay across ranking implementation changes.
	count := 0
	var permute func(int)
	permute = func(i int) {
		if i == len(bids) {
			count++
			data, err := json.Marshal(bids)
			if err != nil {
				t.Fatal(err)
			}
			var replay []bid
			if err := json.Unmarshal(data, &replay); err != nil {
				t.Fatal(err)
			}
			if winner(bids) != want || winner(replay) != want {
				t.Fatalf("winner changed for %v", bids)
			}
			return
		}
		for j := i; j < len(bids); j++ {
			bids[i], bids[j] = bids[j], bids[i]
			permute(i + 1)
			bids[i], bids[j] = bids[j], bids[i]
		}
	}
	permute(0)
	if count != 24 {
		t.Fatal(count)
	}
}
