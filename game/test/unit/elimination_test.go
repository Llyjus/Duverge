package instance_test

import (
	"game/internal/loadout"
	"game/internal/player"
	"testing"
)

func TestEliminationCleanup(t *testing.T) {
	s, e := player.New("a", loadout.Default())
	if e != nil || s.ClearEliminated() == nil {
		t.Fatal(e)
	}
	old := s
	if s.DamageBase(s.BaseHP()) != nil || s.ClearEliminated() != nil || len(s.Roster()) != 0 || len(old.Roster()) != 3 || s.Attributes() != (player.Attributes{}) {
		t.Fatal("roster cleanup")
	}
}
