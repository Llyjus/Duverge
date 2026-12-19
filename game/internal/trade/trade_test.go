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
