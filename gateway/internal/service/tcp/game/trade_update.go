package game

import (
	"bytes"
	"encoding/json"
)

// deliverPersonal already validated the JSON and destination. Require exactly
// one copy of each envelope field since we forward the original bytes.
func validTradeUpdate(topic string, payload []byte) bool {
	field := "offers"
	if topic == "tradeResult" {
		field = "results"
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		switch key {
		case "viewer_id", "revision":
			var value json.RawMessage
			if dec.Decode(&value) != nil {
				return false
			}
		case field:
			var rows []json.RawMessage
			if dec.Decode(&rows) != nil || rows == nil || (topic == "tradeResult" && len(rows) == 0) {
				return false
			}
			for _, row := range rows {
				if row[0] != '{' {
					return false
				}
			}
		default:
			return false
		}
	}
	end, err := dec.Token()
	return err == nil && end == json.Delim('}') && len(seen) == 3
}
