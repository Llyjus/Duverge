// Package production accounts for one player's work within one cycle.
package production

import (
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"sort"
	"time"

	"game/internal/economy"
)

type Rates struct {
	Food       int64 `json:"food"`
	OriginOre  int64 `json:"originOre"`
	CrystalOre int64 `json:"crystalOre"`
}

func Defaults() Rates       { return Rates{Food: 15, OriginOre: 3, CrystalOre: 2} }
func (r Rates) Valid() bool { return r.Food > 0 && r.OriginOre > 0 && r.CrystalOre > 0 }

var ErrInvalid = errors.New("invalid or overflowing production")

type share struct {
	Resource economy.ID `json:"resource"`
	Quantity *big.Rat   `json:"quantity"`
}

// Ledger stores immutable rational quantities. A cell has one resource per cycle.
type Ledger struct{ entries map[int]share }

func (l Ledger) Clone() Ledger {
	return Ledger{entries: maps.Clone(l.entries)}
}

func (l Ledger) Cells() map[int]economy.ID {
	cells := make(map[int]economy.ID, len(l.entries))
	for cell, s := range l.entries {
		cells[cell] = s.Resource
	}
	return cells
}

func (l Ledger) MarshalJSON() ([]byte, error) { return json.Marshal(l.entries) }
func (l *Ledger) UnmarshalJSON(data []byte) error {
	var next Ledger
	if err := json.Unmarshal(data, &next.entries); err != nil {
		return err
	}
	if !next.Valid() {
		return ErrInvalid
	}
	*l = next
	return nil
}

// rounded returns the nearest whole amount, rounding halves up.
func rounded(q *big.Rat) *big.Int {
	n, r := new(big.Int).QuoRem(q.Num(), q.Denom(), new(big.Int))
	if r.Lsh(r, 1).Cmp(q.Denom()) >= 0 {
		n.Add(n, big.NewInt(1))
	}
	return n
}

func (l Ledger) Valid() bool {
	totals := map[economy.ID]*big.Rat{}
	for cell, s := range l.entries {
		if cell < 0 || s.Resource < economy.Food || s.Resource > economy.CrystalOre || s.Quantity == nil || s.Quantity.Sign() < 0 {
			return false
		}
		if totals[s.Resource] == nil {
			totals[s.Resource] = new(big.Rat)
		}
		totals[s.Resource].Add(totals[s.Resource], s.Quantity)
	}
	for _, q := range totals {
		if !rounded(q).IsInt64() {
			return false
		}
	}
	return true
}

// Add credits one worker's elapsed time at the interval in effect during that
// time. Each percentage is a separate multiplier, with 100 meaning unchanged.
func (l *Ledger) Add(cell int, id economy.ID, base int64, elapsed, interval time.Duration, percents ...int) error {
	if cell < 0 || id < economy.Food || id > economy.CrystalOre || base <= 0 || elapsed < 0 || interval <= 0 {
		return ErrInvalid
	}
	old, ok := l.entries[cell]
	if ok && old.Resource != id {
		return ErrInvalid
	}
	q := big.NewRat(int64(elapsed), int64(interval))
	q.Mul(q, new(big.Rat).SetInt64(base))
	for _, p := range percents {
		if p < 0 {
			return ErrInvalid
		}
		q.Mul(q, big.NewRat(int64(p), 100))
	}
	if ok {
		q.Add(q, old.Quantity)
	}
	if !rounded(q).IsInt64() {
		return ErrInvalid
	}
	if l.entries == nil {
		l.entries = make(map[int]share)
	}
	l.entries[cell] = share{id, q}
	return nil
}

type remainder struct {
	cell     int
	fraction *big.Rat
}

// Settle is read-only. Reset the ledger after committing inventory and reserves.
func (l Ledger) Settle(remaining map[int]int64) (map[int]int64, error) {
	if !l.Valid() {
		return nil, ErrInvalid
	}
	out := make(map[int]int64, len(l.entries))
	groups := map[economy.ID][]remainder{}
	for cell, s := range l.entries {
		if s.Resource != economy.Food {
			if n, ok := remaining[cell]; !ok || n < 0 {
				return nil, ErrInvalid
			}
		}
		whole, rem := new(big.Int).QuoRem(s.Quantity.Num(), s.Quantity.Denom(), new(big.Int))
		out[cell] = whole.Int64()
		groups[s.Resource] = append(groups[s.Resource], remainder{cell, new(big.Rat).SetFrac(rem, s.Quantity.Denom())})
	}
	for _, group := range groups {
		sort.Slice(group, func(i, j int) bool {
			if cmp := group[i].fraction.Cmp(group[j].fraction); cmp != 0 {
				return cmp > 0
			}
			return group[i].cell < group[j].cell
		})
		sum := new(big.Rat)
		for _, r := range group {
			sum.Add(sum, r.fraction)
		}
		for _, r := range group[:rounded(sum).Int64()] {
			out[r.cell]++
		}
	}
	// Exhaustion discards a cell's excess without awarding it to another mine.
	for cell, s := range l.entries {
		if s.Resource != economy.Food {
			out[cell] = min(out[cell], remaining[cell])
		}
	}
	return out, nil
}

// Discard removes pending work when another player exhausts this mine.
func (l *Ledger) Discard(cell int) { delete(l.entries, cell) }
