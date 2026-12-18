package character

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

type Profession string

const (
	Military    Profession = "military"
	Production  Profession = "production"
	Exploration Profession = "exploration"
	MaxCost                = 5
)

func Professions() [3]Profession { return [...]Profession{Military, Production, Exploration} }
func (p Profession) Valid() bool { return p == Military || p == Production || p == Exploration }

// Points stores thousandths. Cost is never used to infer power.
type Points int64

const One Points = 1000

type Template struct {
	ID         string
	Name       string
	Hero       bool
	Profession Profession
	Cost       int
	Base       Points
	PassiveIDs []string
}

type Status string

const (
	Idle    Status = "idle"
	Working Status = "working"
	Trapped Status = "trapped"
)

type Instance struct {
	ID, OwnerID string
	Template    Template
	Status      Status
	Modifier    Points
}

type Catalog struct{ entries map[string]Template }

var ErrInvalidTemplate = errors.New("invalid character template")

func validID(s string) bool { return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s) }
func (t Template) Validate() error {
	if !validID(t.ID) || !utf8.ValidString(t.Name) {
		return ErrInvalidTemplate
	}
	for _, key := range t.PassiveIDs {
		if !validID(key) {
			return ErrInvalidTemplate
		}
	}
	if t.Hero {
		if t.Profession != "" || t.Cost != 0 || t.Base != 0 {
			return ErrInvalidTemplate
		}
	} else if !t.Profession.Valid() || t.Cost < 1 || t.Cost > MaxCost || t.Base <= 0 {
		return ErrInvalidTemplate
	}
	return nil
}

func (t Template) Clone() Template {
	t.PassiveIDs = slices.Clone(t.PassiveIDs)
	return t
}
func (t Template) Equal(other Template) bool {
	return t.ID == other.ID && t.Name == other.Name && t.Hero == other.Hero && t.Profession == other.Profession && t.Cost == other.Cost && t.Base == other.Base && slices.Equal(t.PassiveIDs, other.PassiveIDs)
}
func (c Instance) Clone() Instance {
	c.Template = c.Template.Clone()
	return c
}
