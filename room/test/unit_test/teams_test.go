package service

import (
	"room/internal/entity"
	"slices"
	"testing"
)

func TestSwapAndFreeze(t *testing.T) {
	r := entity.Room{HosterID: "a", UserIDs: []string{"a"}, Status: "waiting"}
	if r.Configure(entity.Options{Mode: "duo", Team: 2}) != nil || r.AddMember("b", 1) != nil || r.AddMember("c", 2) != nil || r.AddMember("d", 0) != nil {
		t.Fatal(r)
	}
	r.Prepared = slices.Clone(r.UserIDs)
	if r.Action("a", "chooseTeam", "", "", 1) == nil || r.Action("a", "requestSwap", "", "b", 0) != nil || r.Action("d", "acceptSwap", "", "a", 0) == nil || r.Action("b", "acceptSwap", "", "a", 0) != nil || r.Action("b", "acceptSwap", "", "a", 0) == nil {
		t.Fatal(r)
	}
	if users, e := r.Roster(); e != nil || !slices.Equal(users, []string{"a", "d", "b", "c"}) || !slices.Equal(r.Prepared, []string{"c", "d"}) {
		t.Fatal(users, e, r)
	}
}
func TestLeagueInvitation(t *testing.T) {
	r := entity.Room{HosterID: "a", UserIDs: []string{"a"}, Status: "waiting"}
	if r.Configure(entity.Options{Kind: "league", Mode: "duo", Team: 2}) != nil || r.AddMember("b", 0) == nil || r.Action("a", "inviteTeammate", "", "b", 0) != nil || r.AddMember("c", 0) == nil || r.AddMember("b", 0) != nil || r.Teams["b"] != 2 || r.Action("a", "setMode", "solo", "", 0) == nil {
		t.Fatal(r)
	}
}
