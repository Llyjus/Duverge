package trade

import (
	"bytes"
	"encoding/json"
	"errors"
	"game/internal/economy"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

var errAction = errors.New("invalid market action")

func IsAction(kind string) bool {
	switch kind {
	case "tradeCreate", "tradeAccept", "tradeReject", "tradeCancel", "auctionCancel", "auctionCreate", "systemSell", "auctionBid":
		return true
	}
	return false
}

type fields map[string]func() bool

// Each recognized key consumes its parser once, including escaped spellings.
func object(d *json.Decoder, allowed fields, required ...string) bool {
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return false
	}
	for d.More() {
		t, e := d.Token()
		k, ok := t.(string)
		if e != nil || !ok || allowed[k] == nil || !allowed[k]() {
			return false
		}
		delete(allowed, k)
	}
	for _, k := range required {
		if allowed[k] != nil {
			return false
		}
	}
	t, e := d.Token()
	return e == nil && t == json.Delim('}')
}

func ParseAction(kind string, raw []byte) (Action, error) {
	if !IsAction(kind) || len(raw) > 16<<10 || !utf8.Valid(raw) {
		return Action{}, errAction
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var a Action
	text := func(dst *string) func() bool {
		return func() bool {
			return d.Decode(dst) == nil && *dst != "" && strings.TrimSpace(*dst) == *dst && !strings.ContainsRune(*dst, utf8.RuneError)
		}
	}
	military := func() bool {
		if d.Decode(&a.Give.Military) != nil || len(a.Give.Military) == 0 {
			return false
		}
		seen := make(map[string]bool, len(a.Give.Military))
		for _, id := range a.Give.Military {
			n, err := strconv.ParseUint(id, 10, 64)
			if err != nil || n == 0 || strconv.FormatUint(n, 10) != id || seen[id] {
				return false
			}
			seen[id] = true
		}
		return true
	}
	resources := func(b *Bundle) func() bool {
		return func() bool {
			var values []*int64
			if d.Decode(&values) != nil || len(values) != len(b.Resources) {
				return false
			}
			for i, v := range values {
				if v == nil || *v < 0 {
					return false
				}
				b.Resources[i] = *v
			}
			return true
		}
	}
	give := func() bool {
		return object(d, fields{"resources": resources(&a.Give), "military": military}) && (len(a.Give.Military) > 0 || a.Give.Resources != (economy.Inventory{}))
	}
	want := func() bool {
		return object(d, fields{"resources": resources(&a.Want), "count": func() bool {
			var count *int
			if d.Decode(&count) != nil || count == nil || *count < 0 {
				return false
			}
			a.Want.Count = *count
			return true
		}})
	}
	allowed := fields{"id": text(&a.ID)}
	required := []string{"id"}
	switch kind {
	case "tradeCreate":
		allowed = fields{"target": text(&a.Target), "give": give, "want": want}
		required = []string{"target", "give"}
	case "tradeAccept":
		allowed["give"] = func() bool { return object(d, fields{"military": military}, "military") }
	case "auctionCreate", "systemSell":
		allowed = fields{"give": give}
		required = []string{"give"}
	case "auctionBid":
		allowed["price"] = func() bool { return d.Decode(&a.Price) == nil && a.Price > 0 }
		required = append(required, "price")
	}
	if !object(d, allowed, required...) {
		return Action{}, errAction
	}
	if _, err := d.Token(); err != io.EOF {
		return Action{}, errAction
	}
	return a, nil
}
