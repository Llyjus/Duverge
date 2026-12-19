package instance_test

import (
	"game/internal/character"
	"game/internal/player"
	"reflect"
	"testing"
)

func TestMilitaryTransferAtomicity(t *testing.T) {
	s := initialPlayer(t)
	if _, err := s.Add(character.Military, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus("a:4", character.Working); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	for _, ids := range [][]string{nil, {"a:1", "a:1"}, {"a:1", "a:2"}, {"a:1", "a:4"}, {"a:1", "b:1"}} {
		if _, err := s.ExportMilitary(ids); err == nil || !reflect.DeepEqual(before, s.Snapshot()) {
			t.Fatal(ids)
		}
	}
	good := before.Roster[0]
	good.OwnerID, good.ID = "b", "b:1"
	for _, id := range []string{"a:1", "b:0", "b:01", "b:1", "b:2", "b:3", "b:-1", "b:18446744073709551616"} {
		bad := good
		bad.ID = id
		if err := s.ImportMilitary([]character.Instance{good, bad}); err == nil || !reflect.DeepEqual(before, s.Snapshot()) {
			t.Fatal(id)
		}
	}
	if err := s.ImportMilitary([]character.Instance{good}); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportMilitary([]character.Instance{good}); err == nil {
		t.Fatal("duplicate source")
	}
	cp := s.Snapshot()
	cp.Imported["a:8"] = good
	if _, err := player.Restore(cp); err == nil {
		t.Fatal("orphaned import")
	}
	if err := s.Remove("a:5"); err != nil || len(s.Snapshot().Imported) != 0 {
		t.Fatal("stale provenance", err)
	}
}
