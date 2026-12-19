package trade_test

import (
	"game/internal/economy"
	"game/internal/trade"
	"testing"
)

func TestBundleAndResultRollback(t *testing.T) {
	if (trade.Bundle{}).Valid(false) || !(trade.Bundle{}).Valid(true) || (trade.Bundle{Resources: economy.Inventory{-1}}).Valid(true) {
		t.Fatal("invalid offer or gift")
	}
	var m trade.Market
	for range 20 {
		m.Record([]string{"a"}, trade.Result{ID: "first"})
	}
	n := m.Clone()
	n.Record([]string{"a"}, trade.Result{ID: "next"})
	if len(m.History["a"]) != 16 || m.History["a"][15].ID != "first" {
		t.Fatal("shared history")
	}
}
func TestRecoveryPrice(t *testing.T) {
	b := trade.Bundle{Resources: economy.Inventory{0, 1, 1, 1, 1, 1, 1}, Military: []string{"1"}}
	if n, ok := b.RecoveryPrice(); !ok || n != 1225 {
		t.Fatal(n)
	}
	b.Resources[6] = 1 << 62
	if _, ok := b.RecoveryPrice(); ok {
		t.Fatal("overflow")
	}
}
