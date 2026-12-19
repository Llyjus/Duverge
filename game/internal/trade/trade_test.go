package trade

import (
	"game/internal/economy"
	"testing"
)

func TestBundleAndResultRollback(t *testing.T) {
	if (Bundle{}).Valid(false) || !(Bundle{}).Valid(true) || (Bundle{Resources: economy.Inventory{-1}}).Valid(true) {
		t.Fatal("invalid offer or gift")
	}
	var m Market
	for range 20 {
		m.Record([]string{"a"}, Result{ID: "first"})
	}
	n := m.Clone()
	n.Record([]string{"a"}, Result{ID: "next"})
	if len(m.History["a"]) != 16 || m.History["a"][15].ID != "first" {
		t.Fatal("shared history")
	}
}
func TestRecoveryPrice(t *testing.T) {
	b := Bundle{Resources: economy.Inventory{0, 1, 1, 1, 1, 1, 1}, Military: []string{"1"}}
	if n, ok := b.RecoveryPrice(); !ok || n != 1225 {
		t.Fatal(n)
	}
	b.Resources[6] = 1 << 62
	if _, ok := b.RecoveryPrice(); ok {
		t.Fatal("overflow")
	}
}
