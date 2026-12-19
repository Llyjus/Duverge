package technology

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"
)

const (
	UpgradeAction  = "upgradeTechnology"
	MutationAction = "useManaStone"
)

type Action struct {
	Level      int
	Material   string
	CatalystID string
}

// ParseAction reads exact field names once. Optional fields must be omitted
// when unused, so null and empty strings cannot silently select defaults.
func ParseAction(kind string, raw []byte) (Action, error) {
	if (kind != UpgradeAction && kind != MutationAction) || !utf8.Valid(raw) {
		return Action{}, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return Action{}, ErrInvalid
	}
	var a Action
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] || kind == MutationAction {
			return Action{}, ErrInvalid
		}
		seen[name] = true
		switch name {
		case "level":
			if d.Decode(&a.Level) != nil || a.Level < 1 || a.Level >= len(costs) {
				return Action{}, ErrInvalid
			}
		case "material":
			if d.Decode(&a.Material) != nil || a.Material == "" {
				return Action{}, ErrInvalid
			}
		case "catalyst_id":
			if d.Decode(&a.CatalystID) != nil || !validID(a.CatalystID) {
				return Action{}, ErrInvalid
			}
		default:
			return Action{}, ErrInvalid
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return Action{}, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return Action{}, ErrInvalid
	}
	if kind == UpgradeAction {
		if a.Level == 0 || (a.Material != costs[a.Level].material && !(a.Level > 1 && a.Material == "mana_stone")) {
			return Action{}, ErrInvalid
		}
	}
	return a, nil
}
