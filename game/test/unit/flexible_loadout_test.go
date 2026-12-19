package instance_test

import (
	"game/internal/character"
	"game/internal/loadout"
	"game/internal/player"
	"reflect"
	"testing"
)

func TestFlexibleLoadout(t *testing.T) {
	v := character.DefaultTemplates()
	for i := range v[1:] {
		v[i+1].Cost = 4
	}
	v[1].PassiveIDs = []string{"shield"}
	l, err := loadout.FromTemplates(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Lookup(character.Military, 4); ok {
		t.Fatal("ambiguous cost")
	}
	for _, id := range []string{"", v[0].ID, "unknown"} {
		if _, ok := l.ByID(id); ok {
			t.Fatal(id)
		}
	}
	got, ok := l.ByID(v[1].ID)
	if !ok || !got.Equal(v[1]) {
		t.Fatal(got)
	}
	got.PassiveIDs[0] = "changed"
	if other, _ := l.ByID(v[1].ID); !other.Equal(v[1]) {
		t.Fatal("mutable template")
	}
	v[1].Profession = character.Production
	if _, err := loadout.FromTemplates(v); err == nil {
		t.Fatal("uneven profession counts")
	}
}

func TestFlexibleRosterRestore(t *testing.T) {
	v := character.DefaultTemplates()
	for i := 1; i < len(v); i++ {
		v[i].Cost = 2
	}
	v[1].Cost, v[2].Cost = 1, 1
	l, err := loadout.FromTemplates(v)
	if err != nil {
		t.Fatal(err)
	}
	buyer, err := player.New("buyer", l)
	if err != nil || len(buyer.Roster()) != 0 {
		t.Fatal(buyer.Roster(), err)
	}
	if _, err := player.Restore(buyer.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if buyer.AddBatch(character.Military, 1, 1) == nil || buyer.AddBatchByID(v[0].ID, 1) == nil {
		t.Fatal("invalid recruitment")
	}
	if err := buyer.AddBatchByID(v[2].ID, 2); err != nil {
		t.Fatal(err)
	}
	r := buyer.Roster()
	if len(r) != 2 || r[0].ID == r[1].ID || !r[0].Template.Equal(v[2]) || !r[1].Template.Equal(v[2]) {
		t.Fatal(r)
	}
	foreign := v[3]
	foreign.ID, foreign.Cost = "foreign", 5
	src := character.Instance{ID: "seller:2", OwnerID: "seller", Template: foreign, Status: character.Idle}
	if err := buyer.ImportMilitary([]character.Instance{src}); err != nil {
		t.Fatal(err)
	}
	cp := buyer.Snapshot()
	got, err := player.Restore(cp)
	if err != nil || !reflect.DeepEqual(got.Snapshot(), cp) {
		t.Fatal("round trip", err)
	}
	for _, i := range []int{0, 2} {
		bad := buyer.Snapshot()
		bad.Roster[i].Template.Base++
		if _, err := player.Restore(bad); err == nil {
			t.Fatal("changed template", i)
		}
	}
}
