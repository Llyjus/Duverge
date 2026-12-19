package instance_test

import (
	"game/internal/economy"
	"game/internal/technology"
	"testing"
	"testing/synctest"
)

type mockTechnology struct{}

func (mockTechnology) SpecialTechnology(user string, level int, id, source string) (string, error) {
	if user != "a" || level != 2 || source != "character" || id != "gift" {
		return "", technology.ErrInvalid
	}
	return "test-only", nil
}
func (mockTechnology) Mutation(string, int) (string, error) { return "test-roll", nil }

func TestTechnologyExtensionBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "duo")
		productionOK(t, i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 180}, economy.Change{Resource: economy.CrystalOre, Delta: 75}, economy.Change{Resource: economy.ManaStone, Delta: 4}))
		productionOK(t, i.GrantCatalyst("a", "gift", "character"))
		initial, _ := i.Wallet("a")
		if _, e := i.UpgradeWithCatalyst("g", "a", 1, 1, "", "gift"); e == nil {
			t.Fatal("unconfigured provider")
		}
		if w, _ := i.Wallet("a"); w != initial {
			t.Fatal("fee lost")
		}
		_, e := i.UpgradeTechnology("g", "a", 1, 1, "")
		productionOK(t, e)
		i.RegisterTechnology(technology.Providers{Catalysts: mockTechnology{}, Mutations: mockTechnology{}})
		if _, e = i.UseManaStone("g", "a", 2); e == nil {
			t.Fatal("early mutation")
		}
		if _, e = i.UpgradeWithCatalyst("g", "a", 2, 2, "mana_stone", "other"); e == nil {
			t.Fatal("unowned item")
		}
		_, e = i.UpgradeWithCatalyst("g", "a", 2, 2, "mana_stone", "gift")
		productionOK(t, e)
		for n := 3; n <= 4; n++ {
			_, e = i.UpgradeTechnology("g", "a", uint64(n), n, "mana_stone")
			productionOK(t, e)
		}
		i.RegisterTechnology(technology.Providers{})
		if _, e = i.UseManaStone("g", "a", 5); e == nil {
			t.Fatal("unconfigured mutation")
		}
		if w, _ := i.Wallet("a"); w.Resources[6] != 1 {
			t.Fatal("stone lost")
		}
		i.RegisterTechnology(technology.Providers{Mutations: mockTechnology{}})
		_, e = i.UseManaStone("g", "a", 5)
		productionOK(t, e)
		if s, _ := i.Technology("a"); s.Level != 4 || len(s.Mutations) != 1 || s.History[0].CatalystID != "" || s.History[1].CatalystID != "gift" || len(s.Catalysts) != 0 {
			t.Fatal(s)
		}
		if w, _ := i.Wallet("a"); w.Resources[6] != 0 {
			t.Fatal(w)
		}
	})
}
