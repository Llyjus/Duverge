// Package trade describes the assets committed to a single market event.
package trade

import (
	"game/internal/economy"
	"game/internal/eventqueue"
	"maps"
	"slices"
	"time"
)

type Bundle struct {
	Military  []string          `json:"military,omitempty"`
	Count     int               `json:"count,omitempty"`
	Resources economy.Inventory `json:"resources"`
}

func (b Bundle) Valid(allowEmpty bool) bool {
	return b.Resources.Valid() && b.Count >= 0 && (allowEmpty || len(b.Military) > 0 || b.Resources != (economy.Inventory{}))
}

type Action struct {
	Price  int64  `json:"price,omitempty"`
	ID     string `json:"id,omitempty"`
	Target string `json:"target,omitempty"`
	Give   Bundle `json:"give"`
	Want   Bundle `json:"want"`
}
type Offer struct {
	Bidder        string
	Price         int64
	Round         uint64
	BidAt         time.Time
	Owner, Target string
	Give, Want    Bundle
}
type Result struct {
	Price  int64  `json:"price,omitempty"`
	Won    bool   `json:"won,omitempty"`
	ID     string `json:"id"`
	Status string `json:"status"`
	At     int64  `json:"at_unix_ms"`
}
type Market struct {
	Serial  uint64
	Queue   eventqueue.Queue
	Offers  map[string]Offer
	History map[string][]Result
}

func (m Market) Clone() Market {
	m.Queue = m.Queue.Clone()
	m.Offers = maps.Clone(m.Offers)
	m.History = maps.Clone(m.History)
	return m
}
func (m *Market) Record(users []string, r Result) {
	if m.History == nil {
		m.History = map[string][]Result{}
	}
	for _, u := range users {
		list := m.History[u]
		if len(list) >= 16 {
			list = list[len(list)-15:]
		}
		m.History[u] = append(slices.Clip(list), r)
	}
}
