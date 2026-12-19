package game

import (
	"strings"
	"testing"
)

func TestContactUpdateFields(t *testing.T) {
	const flags = `"discovered_by_me":false,"teammate":true`
	const pos = `,"x":0,"y":-2,"at_unix_ms":1`
	const item = `{"user_id":"b","cause":"base",` + flags + pos + `}`
	const legacy = `{"user_id":"c","cause":"legacy",` + flags + `}`
	valid := func(items string) bool {
		return validContactUpdate([]byte(`{"viewer_id":"a","revision":1,"contacts":[`+items+`]}`), "a")
	}
	third := strings.Replace(item, `"b"`, `"d"`, 1)
	three := item + "," + legacy + "," + third
	if !valid(three) {
		t.Fatal("valid mixed contacts rejected")
	}
	for _, cause := range []string{"base", "production", "contest", "ability"} {
		if !valid(strings.Replace(item, "base", cause, 1)) {
			t.Fatal(cause)
		}
	}
	for _, bad := range []string{"", "null", item + "," + item, three + "," + strings.Replace(item, `"b"`, `"e"`, 1), strings.Replace(legacy, "}", `,"x":null}`, 1), strings.Replace(legacy, "}", `,"at_unix_ms":1}`, 1)} {
		if valid(bad) {
			t.Errorf("accepted [%s]", bad)
		}
	}
	for _, pair := range [][2]string{{`"b"`, `"a"`}, {`"b"`, `""`}, {"base", "unknown"}, {"base", "legacy"}, {pos, ""}, {"false", "null"}, {"true", "1"}, {`"teammate":true,`, ""}, {`"discovered_by_me":false,`, ""}, {`"x":0,`, ""}, {"-2", "null"}, {"-2", "0.5"}, {"ms\":1", "ms\":0"}} {
		if bad := strings.Replace(item, pair[0], pair[1], 1); valid(bad) {
			t.Errorf("accepted %s", bad)
		}
	}
}
