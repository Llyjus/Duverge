package instance_test

import (
	"slices"
	"testing"
	"testing/synctest"
)

func TestContactPermissionsAcrossCombat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		if i.CanTrade("a", "b") || i.CanChat("a", "b") {
			t.Fatal("premature team contact")
		}
		scoutBase6C(t, i, "a", "b")
		if !i.CanChat("b", "a") || !i.CanTrade("a", "b") || attack6C(i, "a", "b", 1) == nil {
			t.Fatal("invalid team permissions")
		}
		scoutBase6C(t, i, "a", "c")
		productionOK(t, attack6C(i, "a", "c", 1))
		if !i.CanChat("c", "a") || !i.CanTrade("a", "c") || !slices.Equal(i.TradeRecipients("a"), []string{"b", "c"}) {
			t.Fatal("contact lost during battle")
		}
		if i.CanChat("b", "c") || i.CanTrade("b", "c") {
			t.Fatal("indirect access")
		}
	})
}
