package population

import "game/internal/character"

type Counts struct{ Military, Production, Exploration int }

func (c Counts) Total() int { return c.Military + c.Production + c.Exploration }

// Count receives the ordinary roster only. Idle characters also consume food.
func Count(roster []character.Instance) Counts {
	var n Counts
	for _, c := range roster {
		switch c.Template.Profession {
		case character.Military:
			n.Military++
		case character.Production:
			n.Production++
		case character.Exploration:
			n.Exploration++
		}
	}
	return n
}
