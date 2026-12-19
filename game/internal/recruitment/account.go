// Package recruitment handles whole points independently of inventory.
package recruitment

import (
	"bytes"
	"encoding/json"
	"errors"
	"game/internal/character"
	"io"
	"math"
)

var ErrInvalid = errors.New("invalid recruitment request or account")
var ErrInsufficient = errors.New("insufficient recruitment points")

type Account struct {
	Balance     int64 `json:"balance"`
	TotalEarned int64 `json:"total_earned"`
	TotalSpent  int64 `json:"total_spent"`
	Amount      int64 `json:"amount"`
}

func (a Account) Valid() bool {
	return a.Amount >= 0 && a.TotalEarned >= 0 && a.TotalSpent >= 0 && a.Balance >= 0 && a.TotalEarned-a.TotalSpent == a.Balance
}
func (a *Account) Credit(cycles int64) error {
	if !a.Valid() || cycles <= 0 || a.Amount > (math.MaxInt64-a.TotalEarned)/cycles {
		return ErrInvalid
	}
	a.TotalEarned += cycles * a.Amount
	a.Balance += cycles * a.Amount
	return nil
}
func (a *Account) Spend(n int64) error {
	if !a.Valid() || n <= 0 {
		return ErrInvalid
	}
	if n > a.Balance {
		return ErrInsufficient
	}
	a.Balance -= n
	a.TotalSpent += n
	return nil
}

const MaxBatch = 100

type Request struct {
	TemplateID string               `json:"template_id"`
	Profession character.Profession `json:"profession"`
	Cost       int                  `json:"cost"`
	Quantity   int                  `json:"quantity"`
}

func Parse(data []byte) (Request, error) {
	var r Request
	if len(data) > 256 {
		return r, ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	// Require each exact wire key once. Struct decoding alone accepts
	// duplicate keys and case-insensitive aliases.
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return r, ErrInvalid
	}
	fields := map[string]any{"template_id": &r.TemplateID, "profession": &r.Profession, "cost": &r.Cost, "quantity": &r.Quantity}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil || dec.Decode(fields[key]) != nil {
			return Request{}, ErrInvalid
		}
		delete(fields, key)
	}
	if _, err := dec.Token(); err != nil || dec.Decode(new(any)) != io.EOF || r.Quantity < 1 || r.Quantity > MaxBatch {
		return Request{}, ErrInvalid
	}
	if fields["template_id"] == nil {
		if len(fields) != 2 || r.TemplateID == "" {
			return Request{}, ErrInvalid
		}
	} else if len(fields) != 1 || !r.Profession.Valid() || r.Cost < 1 || r.Cost > character.MaxCost {
		return Request{}, ErrInvalid
	}
	return r, nil
}
