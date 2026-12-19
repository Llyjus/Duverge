package instance_test

import (
	"fmt"
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/player"
	"reflect"
	"slices"
	"testing"
)

func TestEmbeddedCharacterRoster(t *testing.T) {
	catalog := character.Roster()
	for i := 1; i <= 6; i++ {
		id := fmt.Sprintf("hero-%d", i)
		h, ok := catalog.Lookup(id)
		if !ok || !h.Hero || h.Name == "" || len(h.PassiveIDs) != 0 || h.Validate() != nil {
			t.Fatalf("%s: %+v", id, h)
		}
	}
	defaults := loadout.Default()
	for i := range 28 {
		id := fmt.Sprintf("unit-%d", i)
		unit, ok := catalog.Lookup(id)
		base, found := defaults.Lookup(unit.Profession, unit.Cost)
		if !ok || !found || unit.Hero || unit.Name == "" || unit.Base != base.Base {
			t.Fatalf("%s: %+v", id, unit)
		}
	}
	if defaults.Hero().ID != "pioneer" || !reflect.DeepEqual(defaults.Templates(), character.DefaultTemplates()) {
		t.Fatal("default preset changed")
	}
}

func TestLockRosterIDs(t *testing.T) {
	ids := []string{"hero-1",
		"unit-4", "unit-1", "unit-2", "unit-3", "unit-0",
		"unit-6", "unit-7", "unit-8", "unit-9", "unit-27",
		"unit-17", "unit-16", "unit-15", "unit-14", "unit-13"}
	locked, err := loadout.LockIDs(ids)
	if err != nil {
		t.Fatal(err)
	}
	for i, tmpl := range locked.Templates() {
		if tmpl.ID != ids[i] {
			t.Fatalf("slot %d: %s", i, tmpl.ID)
		}
	}
	if _, ok := locked.Lookup(character.Military, 2); ok {
		t.Fatal("ambiguous cost")
	}
	for _, preset := range []loadout.Locked{locked, loadout.Default()} {
		p, err := player.New("a", preset)
		if err != nil {
			t.Fatal(err)
		}
		saved := p.Snapshot()
		restored, err := player.Restore(saved)
		if err != nil || !reflect.DeepEqual(restored.Snapshot(), saved) {
			t.Fatal("preset restore", err)
		}
	}
	for name, invalid := range map[string][]string{
		"empty": nil, "short": ids[:15], "extra": append(slices.Clone(ids), "unit-12"),
		"duplicate":    slices.Replace(slices.Clone(ids), 1, 2, "unit-1"),
		"unknown":      slices.Replace(slices.Clone(ids), 1, 2, "unit-28"),
		"legacy":       slices.Replace(slices.Clone(ids), 0, 1, "pioneer"),
		"second hero":  slices.Replace(slices.Clone(ids), 1, 2, "hero-2"),
		"missing hero": slices.Replace(slices.Clone(ids), 0, 1, "unit-5"),
		"wrong count":  slices.Replace(slices.Clone(ids), 1, 2, "unit-12"),
	} {
		if _, err := loadout.LockIDs(invalid); err != loadout.ErrInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	ids[1], ids[6] = ids[6], ids[1]
	if _, err := loadout.LockIDs(ids); err != loadout.ErrInvalid {
		t.Fatal("wrong profession order", err)
	}
}
