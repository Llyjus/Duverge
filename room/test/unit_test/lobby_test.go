package service

import (
	"room/internal/entity"
	"testing"
)

func TestLobbyModes(t *testing.T) {
	for _, c := range []struct {
		kind  string
		limit int64
	}{{"custom", 4}, {"match", 3}, {"ranked", 2}, {"league", 1}} {
		r := entity.Room{HosterID: "a", UserIDs: []string{"a"}, Status: "waiting"}
		if r.Configure(entity.Options{Kind: c.kind}) != nil || r.MaximumSize != c.limit || r.Mode != "solo" {
			t.Fatal(r)
		}
		r.Prepared = []string{"a"}
		if r.Action("b", "setMode", "duo", "", 0) == nil || r.Action("a", "setMode", "duo", "", 0) != nil || len(r.Prepared) != 0 || r.Teams["a"] != 1 {
			t.Fatal(r)
		}
		if c.kind == "league" && r.MaximumSize != 2 {
			t.Fatal(r)
		}
		r.Status = "in_game"
		if r.Action("a", "setMode", "solo", "", 0) == nil {
			t.Fatal(r)
		}
	}
}
