package instance_test

import (
	"game/internal/instance"
	"testing"
)

func TestPlayerValidation(t *testing.T) {
	i, e := instance.NewGameInstanceForRoom("match", "r")
	if e != nil {
		t.Fatal(e)
	}
	if e = i.Start(); e != nil {
		t.Fatal(e)
	}
	defer i.Stop()
	if _, e = i.Join("g", "wrong", "u"); e == nil {
		t.Fatal("wrong room")
	}
	if _, e = i.Join("g", "r", "u"); e != nil {
		t.Fatal(e)
	}
	for _, v := range []struct {
		gw, user   string
		seq        uint64
		kind, data string
	}{
		{"g", "u", 2, "move", `{"dx":1}`},
		{"g", "u", 1, "move", `{"dy":-2}`},
		{"g", "u", 1, "move", `{}`},
		{"g", "u", 1, "jump", `{"dy":1}`},
		{"g", "v", 1, "move", `{"dy":1}`},
		{"other", "u", 1, "move", `{"dy":1}`},
	} {
		if _, e = i.Move(v.gw, v.user, v.seq, v.kind, []byte(v.data)); e == nil {
			t.Fatal(v)
		}
	}
	state, e := i.Move("g", "u", 1, "move", []byte(`{"dy":1}`))
	if e != nil || state.Revision != 2 {
		t.Fatal(e, state)
	}
	if _, _, e := i.Complete(); e != nil {
		t.Fatal(e)
	}
	if _, e = i.Move("g", "u", 2, "move", []byte(`{"dx":1}`)); e == nil {
		t.Fatal("move after completion")
	}
}
