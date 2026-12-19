package instance_test

import (
	"game/internal/technology"
	"testing"
)

func TestTechnologyActions(t *testing.T) {
	for raw, want := range map[string]technology.Action{
		`{"level":1}`: {Level: 1},
		`{"material":"tier1_core","level":2,"catalyst_id":"item"}`: {Level: 2, Material: "tier1_core", CatalystID: "item"},
		`{"level":3,"material":"tier2_core"}`:                      {Level: 3, Material: "tier2_core"},
		`{"level":4,"material":"tier3_core"}`:                      {Level: 4, Material: "tier3_core"},
		`{"level":2,"material":"mana_stone"}`:                      {Level: 2, Material: "mana_stone"},
	} {
		if got, err := technology.ParseAction("upgradeTechnology", []byte(raw)); err != nil || got != want {
			t.Errorf("%s: %+v %v", raw, got, err)
		}
	}
	if _, err := technology.ParseAction("useManaStone", []byte(" { } ")); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", "null", "[]", "{}", "{", `{"level":0}`, `{"level":5}`, `{"Level":1}`, `{"level":null}`, `{"level":"1"}`, `{"level":1.0}`, `{"level":1,"\u006cevel":1}`, `{"level":1,"source":"x"}`, `{"level":1,"material":null}`, `{"level":1,"material":""}`, `{"level":1,"material":"mana_stone"}`, `{"level":2}`, `{"level":2,"material":"tier2_core"}`, `{"level":1,"catalyst_id":null}`, `{"level":1,"catalyst_id":false}`, `{"level":1,"catalyst_id":" "}`, `{"level":1}{}`, `{"level":1}x`} {
		if _, err := technology.ParseAction("upgradeTechnology", []byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{"", "null", "[]", "{} null", `{"level":4}`, `{"effect":"x"}`} {
		if _, err := technology.ParseAction("useManaStone", []byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := technology.ParseAction("unknown", []byte("{}")); err == nil {
		t.Fatal("unknown action accepted")
	}
}
