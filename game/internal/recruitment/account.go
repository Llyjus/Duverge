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

// Dedicated holds the remaining one-time starting credits.
type Dedicated struct {
	Military    int64 `json:"military"`
	Production  int64 `json:"production"`
	Exploration int64 `json:"exploration"`
}

func (d Dedicated) valid() bool {
	return d.Military >= 0 && d.Military <= 1 &&
		d.Production >= 0 && d.Production <= 1 &&
		d.Exploration >= 0 && d.Exploration <= 1
}

// Balance and the lifetime totals track free points. Legacy accounts
// restore with no dedicated points and never receive the starting grant.
type Account struct {
	Dedicated   Dedicated `json:"dedicated"`
	Balance     int64     `json:"balance"`
	TotalEarned int64     `json:"total_earned"`
	TotalSpent  int64     `json:"total_spent"`
	Amount      int64     `json:"amount"`
}

func (a Account) Valid() bool {
	return a.Dedicated.valid() && a.Amount >= 0 && a.TotalEarned >= 0 && a.TotalSpent >= 0 && a.Balance >= 0 && a.TotalEarned-a.TotalSpent == a.Balance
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

// NewStarting grants starting points once. The caller sets Amount from the game rules.
func NewStarting() Account {
	return Account{
		Balance: 2, TotalEarned: 2,
		Dedicated: Dedicated{Military: 1, Production: 1, Exploration: 1},
	}
}

// SpendFor consumes a matching dedicated point before charging free points.
func (a *Account) SpendFor(p character.Profession, amount int64) error {
	if !a.Valid() || amount <= 0 {
		return ErrInvalid
	}
	var credit *int64
	switch p {
	case character.Military:
		credit = &a.Dedicated.Military
	case character.Production:
		credit = &a.Dedicated.Production
	case character.Exploration:
		credit = &a.Dedicated.Exploration
	default:
		return ErrInvalid
	}
	free := amount - *credit
	if free > 0 {
		if err := a.Spend(free); err != nil {
			return err
		}
	}
	*credit = 0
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
