package instance_test

import (
	"game/internal/player"
	"testing"
)

func TestEliminationCleanup(t *testing.T) {
	s := playerWithEachProfession(t)
	if s.ClearEliminated() == nil {
		t.Fatal("cleared active player")
	}
	old := s
	if s.DamageBase(s.BaseHP()) != nil || s.ClearEliminated() != nil || len(s.Roster()) != 0 || len(old.Roster()) != 3 || s.Attributes() != (player.Attributes{}) {
		t.Fatal("roster cleanup")
	}
}
