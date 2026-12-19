// Package economy stores whole resources in stable wire ID order.
package economy

import (
	"encoding/json"
	"errors"
	"math"
	"math/bits"
)

type ID int

const (
	Food ID = iota + 1
	OriginOre
	CrystalOre
	Tier1Core
	Tier2Core
	Tier3Core
	ManaStone
)

var ErrInvalid = errors.New("invalid or unaffordable resource change")

type Inventory [7]int64
type Change struct {
	Resource ID
	Delta    int64
}

func New() Inventory { return Inventory{300} }
func (a Inventory) Valid() bool {
	for _, v := range a {
		if v < 0 {
			return false
		}
	}
	return true
}
func (a Inventory) Balance(id ID) (int64, error) {
	if id < Food || id > ManaStone {
		return 0, ErrInvalid
	}
	return a[id-1], nil
}

// Apply validates each intermediate balance on a private copy.
func (a *Inventory) Apply(changes ...Change) error {
	next := *a
	for _, c := range changes {
		v, err := next.Balance(c.Resource)
		if err != nil || v < 0 || c.Delta < -v || c.Delta > math.MaxInt64-v {
			return ErrInvalid
		}
		next[c.Resource-1] += c.Delta
	}
	*a = next
	return nil
}

// Scale rounds value*n/d to nearest, ties upward, with a 128-bit product.
func Scale(value, n, d int64) (int64, error) {
	if value < 0 || n < 0 || d <= 0 {
		return 0, ErrInvalid
	}
	hi, lo := bits.Mul64(uint64(value), uint64(n))
	if hi >= uint64(d) {
		return 0, ErrInvalid
	}
	q, r := bits.Div64(hi, lo, uint64(d))
	if q > math.MaxInt64 {
		return 0, ErrInvalid
	}
	if r*2 >= uint64(d) {
		q++
	}
	if q > math.MaxInt64 {
		return 0, ErrInvalid
	}
	return int64(q), nil
}

type Amount struct {
	Resource ID
	Quantity int64
}

func (a Inventory) Get(id ID) (int64, error)          { return a.Balance(id) }
func (a *Inventory) Add(id ID, n int64) error         { return a.AddBatch(Amount{id, n}) }
func (a *Inventory) Spend(id ID, n int64) error       { return a.SpendBatch(Amount{id, n}) }
func (a Inventory) CanAfford(items ...Amount) bool    { return a.SpendBatch(items...) == nil }
func (a *Inventory) AddBatch(items ...Amount) error   { return a.batch(1, items) }
func (a *Inventory) SpendBatch(items ...Amount) error { return a.batch(-1, items) }
func (a *Inventory) batch(sign int64, items []Amount) error {
	if len(items) == 0 {
		return ErrInvalid
	}
	next := *a
	for _, item := range items {
		if item.Quantity <= 0 || next.Apply(Change{item.Resource, sign * item.Quantity}) != nil {
			return ErrInvalid
		}
	}
	*a = next
	return nil
}

// UnmarshalJSON rejects truncated and oversized checkpoint arrays.
func (a *Inventory) UnmarshalJSON(data []byte) error {
	var values []*int64
	if json.Unmarshal(data, &values) != nil || len(values) != len(a) {
		return ErrInvalid
	}
	var next Inventory
	for j, v := range values {
		if v == nil || *v < 0 {
			return ErrInvalid
		}
		next[j] = *v
	}
	*a = next
	return nil
}
