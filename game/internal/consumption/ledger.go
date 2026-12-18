// Package consumption accounts for one player's food usage within one cycle.
package consumption

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"time"
)

var ErrInvalid = errors.New("invalid or overflowing food consumption")

// Ledger shares immutable totals across value copies. A nil total means zero.
type Ledger struct{ total *big.Rat }

// Add records a segment at the current interval. weighted sums each person's
// percentage (100 per ordinary person). Each further percentage multiplies it.
func (l *Ledger) Add(base, weighted int64, elapsed, interval time.Duration, percents ...int) error {
	if base < 0 || weighted < 0 || elapsed < 0 || interval <= 0 {
		return ErrInvalid
	}
	q := big.NewRat(int64(elapsed), int64(interval))
	q.Mul(q, new(big.Rat).SetInt64(base))
	q.Mul(q, big.NewRat(weighted, 100))
	for _, p := range percents {
		if p < 0 {
			return ErrInvalid
		}
		q.Mul(q, big.NewRat(int64(p), 100))
	}
	if q.Sign() == 0 {
		return nil
	}
	if l.total != nil {
		q.Add(q, l.total)
	}
	next := Ledger{total: q}
	if !next.Valid() {
		return ErrInvalid
	}
	*l = next
	return nil
}

// Amount rounds the entire cycle to the nearest unit, with ties upward.
func (l Ledger) Amount() (int64, error) {
	if l.total == nil {
		return 0, nil
	}
	if l.total.Sign() < 0 {
		return 0, ErrInvalid
	}
	d := l.total.Denom()
	n, r := new(big.Int).QuoRem(l.total.Num(), d, new(big.Int))
	if r.Lsh(r, 1).Cmp(d) >= 0 {
		n.Add(n, big.NewInt(1))
	}
	if !n.IsInt64() {
		return 0, ErrInvalid
	}
	return n.Int64(), nil
}

func (l Ledger) Valid() bool { _, err := l.Amount(); return err == nil }

func (l Ledger) MarshalJSON() ([]byte, error) {
	if l.total == nil {
		return json.Marshal("0")
	}
	return json.Marshal(l.total)
}

func (l *Ledger) UnmarshalJSON(data []byte) error {
	var q *big.Rat
	if err := json.Unmarshal(data, &q); err != nil {
		return err
	}
	next := Ledger{total: q}
	if q == nil || !next.Valid() {
		return ErrInvalid
	}
	if q.Sign() == 0 {
		next.total = nil
	}
	*l = next
	return nil
}

// Settle consumes stock and carries forward any unpaid cost without interest.
func Settle(stock, debt, cost int64) (newStock, newDebt int64, err error) {
	if stock < 0 || debt < 0 || cost < 0 || (stock > 0 && debt > 0) || cost > math.MaxInt64-debt {
		return stock, debt, ErrInvalid
	}
	paid := min(stock, cost)
	return stock - paid, debt + (cost - paid), nil
}

// Credit pays down debt first. This is Settle with the two balances reversed.
func Credit(stock, debt, income int64) (newStock, newDebt int64, err error) {
	newDebt, newStock, err = Settle(debt, stock, income)
	return
}
