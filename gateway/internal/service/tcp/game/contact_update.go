package game

import (
	"bytes"
	"encoding/json"
)

// deliverPersonal already checked the viewer and revision. Keep the allowed
// fields narrow because the original payload is forwarded to the socket.
func validContactUpdate(payload []byte, viewer string) bool {
	var update struct {
		Viewer   string `json:"viewer_id"`
		Revision uint64 `json:"revision"`
		Contacts []struct {
			User       string          `json:"user_id"`
			Cause      string          `json:"cause"`
			Discovered *bool           `json:"discovered_by_me"`
			Teammate   *bool           `json:"teammate"`
			X          json.RawMessage `json:"x"`
			Y          json.RawMessage `json:"y"`
			At         json.RawMessage `json:"at_unix_ms"`
		} `json:"contacts"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if dec.Decode(&update) != nil || len(update.Contacts) < 1 || len(update.Contacts) > 3 {
		return false
	}
	seen := make(map[string]bool)
	for _, c := range update.Contacts {
		if c.User == "" || c.User == viewer || seen[c.User] || c.Discovered == nil || c.Teammate == nil {
			return false
		}
		seen[c.User] = true
		switch c.Cause {
		case "legacy":
			if c.X != nil || c.Y != nil || c.At != nil {
				return false
			}
		case "base", "production", "contest", "ability":
			var x, y, at *int64
			if json.Unmarshal(c.X, &x) != nil || x == nil || json.Unmarshal(c.Y, &y) != nil || y == nil || json.Unmarshal(c.At, &at) != nil || at == nil || *at <= 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
