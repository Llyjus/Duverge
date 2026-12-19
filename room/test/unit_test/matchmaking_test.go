package service

import (
	"room/internal/entity"
	"slices"
	"testing"
)

func party(kind, mode string, users ...string) entity.Room {
	r := entity.Room{RoomID: users[0], HosterID: users[0], UserIDs: users, Status: "searching"}
	if e := r.Configure(entity.Options{Kind: kind, Mode: mode}); e != nil {
		panic(e)
	}
	r.Prepared = slices.Clone(users)
	return r
}
func TestPartyPacking(t *testing.T) {
	triple := party("match", "duo", "a", "b", "c")
	one := party("match", "duo", "d")
	for _, other := range []entity.Room{party("ranked", "duo", "e"), party("match", "solo", "e"), party("league", "duo", "e")} {
		if _, ok := entity.Assemble(triple, []entity.Room{other}); ok {
			t.Fatal("mixed pools")
		}
	}
	r, ok := entity.Assemble(one, []entity.Room{triple})
	if !ok || r.Teams["a"] != r.Teams["c"] || r.Teams["d"] != r.Teams["b"] || r.Teams["a"] == r.Teams["b"] {
		t.Fatal(r)
	}
	pair := party("ranked", "duo", "a", "b")
	opponents := party("ranked", "duo", "c", "d")
	pair.Teams["b"] = 1
	if _, ok := entity.Assemble(pair, []entity.Room{opponents}); ok {
		t.Fatal("incompatible teams")
	}
	opponents.Teams["d"] = 1
	if _, ok := entity.Assemble(pair, []entity.Room{opponents}); !ok {
		t.Fatal("team flip")
	}
	if party("league", "duo", "a").ValidParty() {
		t.Fatal("league missing partner")
	}
}
