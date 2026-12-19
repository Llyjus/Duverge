package trade

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
)

// Precedes breaks equal bids at the same instant. Each bidder gets a stable
// rank independent of arrival order and of other auctions in the match.
func Precedes(seed int64, id string, round uint64, a, b string) bool {
	rank := func(bidder string) [sha256.Size]byte {
		key := binary.BigEndian.AppendUint64(nil, uint64(seed))
		key = binary.BigEndian.AppendUint64(key, round)
		key = binary.BigEndian.AppendUint64(key, uint64(len(id)))
		key = append(key, id...)
		key = append(key, bidder...)
		return sha256.Sum256(key)
	}
	x, y := rank(a), rank(b)
	if x == y {
		return a < b
	}
	return bytes.Compare(x[:], y[:]) < 0
}
