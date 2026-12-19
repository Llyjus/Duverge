package instance_test

import (
	"game/internal/economy"
	"game/internal/technology"
	"testing"
	"time"
)

type techProvider struct{}

func (techProvider) LevelEffect(string, int) (string, error) { return "ordinary", nil }
func (techProvider) SpecialTechnology(user string, level int, id, source string) (string, error) {
	if user != "a" || source != "terrain" || id != "item" || level != 2 {
		return "", technology.ErrInvalid
	}
	return "terrain-effect", nil
}
func TestCatalystBoundOnlyAtPurchase(t *testing.T) {
	s, e := (technology.State{}).Grant("item", "terrain")
	if e != nil {
		t.Fatal(e)
	}
	stock := economy.Inventory{0, 60, 15, 1}
	now := time.Now()
	rules := technology.Providers{Levels: techProvider{}, Catalysts: techProvider{}}
	if _, got, e := s.UpgradeWith("a", stock, 1, "", "item", now, rules); e == nil || got != stock {
		t.Fatal("failed condition charged")
	}
	s, stock, e = s.UpgradeWith("a", stock, 1, "", "", now, rules)
	if e != nil || s.History[0].BaseEffect != "ordinary" || s.History[0].Special != "" {
		t.Fatal(s, e)
	}
	if _, _, e = s.UpgradeWith("a", stock, 1, "", "item", now, rules); e == nil {
		t.Fatal("retroactive catalyst")
	}
	next, left, e := s.UpgradeWith("a", stock, 2, "tier1_core", "item", now, rules)
	if e != nil || left != (economy.Inventory{}) || len(next.Catalysts) != 0 || s.Catalysts["item"] != "terrain" || next.History[1].Special != "terrain-effect" {
		t.Fatal(next, e)
	}
	if _, e = next.Grant("item", "terrain"); e == nil {
		t.Fatal("reused item")
	}
	next.History[1].Source = ""
	if next.Valid() {
		t.Fatal("missing source")
	}
}
