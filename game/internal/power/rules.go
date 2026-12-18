package power

import (
	"errors"
	"game/internal/character"
	"math"
)

type Points = character.Points

const One = character.One

type Value struct{ Base, Effective Points }
type Totals struct{ Military, Production, Exploration Value }

func Sum(roster []character.Instance) (Totals, error) {
	var out Totals
	for _, c := range roster {
		if err := c.Validate(); err != nil {
			return Totals{}, err
		}
		var v *Value
		switch c.Template.Profession {
		case character.Military:
			v = &out.Military
		case character.Production:
			v = &out.Production
		case character.Exploration:
			v = &out.Exploration
		}
		base := c.Template.Base
		effective := base + c.Modifier
		if v.Base > math.MaxInt64-base || v.Effective > math.MaxInt64-effective {
			return Totals{}, errors.New("power overflow")
		}
		v.Base += base
		v.Effective += effective
	}
	return out, nil
}
