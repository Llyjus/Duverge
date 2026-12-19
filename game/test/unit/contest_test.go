package instance_test

import (
	"game/internal/production"
	"testing"
)

func TestContestRevisionParsing(t *testing.T) {
	const base = `{"character_id":"2","x":0,"y":-1`
	for _, kind := range []string{"assignProduction", "contestResource"} {
		for suffix, want := range map[string]uint64{`}`: 0, `,"tile_revision":1}`: 1, `,"tile_revision":18446744073709551615}`: ^uint64(0)} {
			a, err := production.ParseAction(kind, []byte(base+suffix))
			if err != nil || a.ID != "2" || a.To.X != 0 || a.To.Y != -1 || a.Revision != want {
				t.Errorf("%s %s: %+v %v", kind, suffix, a, err)
			}
		}
		for _, bad := range []string{"0", "-1", "1.0", "1e1", "null", "true", `"1"`, "18446744073709551616", `1,"tile_revision":2`} {
			if _, err := production.ParseAction(kind, []byte(base+`,"tile_revision":`+bad+"}")); err == nil {
				t.Errorf("%s accepted %s", kind, bad)
			}
		}
	}
	const pair = `{"from":{"x":0,"y":1},"to":{"x":1,"y":2}`
	for kind, prefix := range map[string]string{"replaceProduction": base, "recallProduction": `{"x":0,"y":1`, "transferProduction": pair, "swapProduction": pair} {
		if _, err := production.ParseAction(kind, []byte(prefix+`,"tile_revision":1}`)); err == nil {
			t.Errorf("%s accepted revision", kind)
		}
	}
}
