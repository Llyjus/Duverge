package survival

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

func validSerial(serial string) bool {
	n, err := strconv.ParseUint(serial, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == serial
}

func validID(full string) bool {
	i := strings.LastIndexByte(full, ':')
	return i > 0 && utf8.ValidString(full[:i]) && validSerial(full[i+1:])
}

// ParseAssignWater accepts exactly one local ID. Only the authenticated owner
// contributes the prefix, including any colons in that owner's account ID.
func ParseAssignWater(raw []byte, owner string) (string, error) {
	if len(raw) > 256 || owner == "" || !utf8.ValidString(owner) {
		return "", ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return "", ErrInvalid
	}
	if t, err := d.Token(); err != nil || t != "character_id" {
		return "", ErrInvalid
	}
	var serial string
	if d.Decode(&serial) != nil || !validSerial(serial) {
		return "", ErrInvalid
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return "", ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return "", ErrInvalid
	}
	return owner + ":" + serial, nil
}
