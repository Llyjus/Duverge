package instance_test

import (
	"game/internal/economy"
	"game/internal/player"
	"testing"
	"testing/synctest"
)

func TestTechnologyTransactions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 180}, economy.Change{Resource: economy.CrystalOre, Delta: 75}, economy.Change{Resource: economy.Tier1Core, Delta: 1}, economy.Change{Resource: economy.ManaStone, Delta: 3}))
		before, _ := i.Wallet("a")
		if _, e := i.UpgradeTechnology("other", "a", 1, 1, ""); e == nil {
			t.Fatal("wrong gateway")
		}
		results := make(chan error, 8)
		for range 8 {
			go func() { _, e := i.UpgradeTechnology("g", "a", 1, 1, ""); results <- e }()
		}
		successes := 0
		for range 8 {
			if <-results == nil {
				successes++
			}
		}
		if successes != 1 {
			t.Fatal(successes)
		}
		for j, m := range []string{"tier1_core", "mana_stone", "mana_stone"} {
			level := j + 2
			if level == 3 {
				old, _ := i.Wallet("a")
				if _, e := i.UpgradeTechnology("g", "a", 3, 3, "tier2_core"); e == nil {
					t.Fatal("spent stone automatically")
				}
				if w, _ := i.Wallet("a"); w != old {
					t.Fatal("failed upgrade charged")
				}
			}
			_, e := i.UpgradeTechnology("g", "a", uint64(level), level, m)
			productionOK(t, e)
		}
		w, _ := i.Wallet("a")
		if w.Resources != (economy.Inventory{before.Resources[0], 0, 0, 0, 0, 0, 1}) || w.Recruitment != before.Recruitment {
			t.Fatal(w)
		}
		if s, _ := i.Technology("b"); s.Level != 0 {
			t.Fatal("shared team tech")
		}
		s, _ := i.Technology("a")
		if s.Level != 4 || len(s.History) != 4 {
			t.Fatal(s)
		}
		s.History[0].Level = 99
		if s, _ = i.Technology("a"); s.History[0].Level != 1 {
			t.Fatal("snapshot alias")
		}
		if _, e := i.UpgradeTechnology("g", "a", 5, 5, "mana_stone"); e == nil {
			t.Fatal("above cap")
		}
		productionOK(t, i.TransitionPlayer("a", player.Eliminated))
		if _, e := i.UpgradeTechnology("g", "a", 5, 4, "mana_stone"); e == nil {
			t.Fatal("eliminated")
		}
	})
}
