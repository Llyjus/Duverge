package game

import "testing"

func TestTradeEnvelope(t *testing.T) {
	for _, tc := range []struct {
		topic, fields string
		valid         bool
	}{
		{"tradeUpdate", `"offers":[]`, true},
		{"tradeUpdate", `"offers":[{"id":"x"}]`, true},
		{"tradeResult", `"results":[{"id":"x"}]`, true},
		{"tradeResult", `"results":[]`, false},
		{"tradeResult", `"offers":[{}]`, false},
		{"tradeUpdate", `"offers":null`, false},
		{"tradeUpdate", `"offers":[null]`, false},
		{"tradeUpdate", `"offers":[],"viewer_id":"b"`, false},
		{"tradeUpdate", `"offers":[],"target_id":""`, false},
		{"tradeUpdate", `"offers":[],"view":{}`, false},
	} {
		if validTradeUpdate(tc.topic, []byte(`{"viewer_id":"a","revision":1,`+tc.fields+`}`)) != tc.valid {
			t.Error(tc.topic, tc.fields)
		}
	}
}
