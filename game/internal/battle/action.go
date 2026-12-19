package battle

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"
)

// ParseAction accepts local serials only. Read keys explicitly so duplicate
// keys and case variants cannot silently override an earlier value.
func ParseAction(kind, user string, data []byte) (string, []string, error) {
	deploy := kind == "deployBattle"
	if (!deploy && kind != "confirmBattle" && kind != "abandonBattle") || !validName(user) || !utf8.Valid(data) {
		return "", nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return "", nil, ErrInvalid
	}
	var id string
	var ids []string
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return "", nil, ErrInvalid
		}
		switch key {
		case "battle_id":
			if id != "" || d.Decode(&id) != nil || id == "" {
				return "", nil, ErrInvalid
			}
		case "character_ids":
			if !deploy || ids != nil || d.Decode(&ids) != nil || ids == nil {
				return "", nil, ErrInvalid
			}
			for i, serial := range ids {
				ids[i] = user + ":" + serial
			}
			if !(Side{User: user, IDs: ids}).valid() {
				return "", nil, ErrInvalid
			}
		default:
			return "", nil, ErrInvalid
		}
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') || id == "" || (deploy && ids == nil) {
		return "", nil, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return "", nil, ErrInvalid
	}
	return id, ids, nil
}
