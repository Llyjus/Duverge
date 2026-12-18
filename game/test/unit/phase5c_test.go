package instance_test

import (
	"game/internal/production"
	"strings"
	"testing"
)

func TestPhase5CParse(t *testing.T) {
	for _, k := range []string{"assignProduction", "replaceProduction"} {
		a, e := production.ParseAction(k, []byte(`{"y":0,"x":-3,"character_id":"2"}`))
		if e != nil || a.ID != "2" || a.To.X != -3 {
			t.Fatal(a, e)
		}
		for _, id := range []string{"0", "-1", "b:1", "01", "+1", "18446744073709551616"} {
			if _, e := production.ParseAction(k, []byte(`{"x":0,"y":0,"character_id":"`+id+`"}`)); e == nil {
				t.Fatal(id)
			}
		}
	}
	for _, raw := range []string{`{"x":0}`, `{"x":null,"y":0}`, `{"x":1.0,"y":0}`, `{"x":0,"x":0,"y":0}`, `{"x":0,"y":0}{}`, `{"x":0,"y":0,"owner":"a"}`, strings.Repeat(" ", 513) + `{"x":0,"y":0}`} {
		if _, e := production.ParseAction("recallProduction", []byte(raw)); e == nil {
			t.Fatal(raw)
		}
	}
	for _, k := range []string{"transferProduction", "swapProduction"} {
		if _, e := production.ParseAction(k, []byte(`{"from":{"x":0,"x":1,"y":0},"to":{"x":1,"y":0}}`)); e == nil {
			t.Fatal(k)
		}
	}
}
