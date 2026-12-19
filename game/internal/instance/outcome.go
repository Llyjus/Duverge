package instance

import (
	"encoding/json"
	"game/internal/economy"
	"time"
)

// All counters are value types so transaction rollback includes the entire
// scorecard, independently of the bounded battle history.
type Score struct {
	Recruited  int               `json:"recruited"`
	Scouts     int               `json:"scouted_tiles"`
	Production economy.Inventory `json:"production"`
	Claims     int               `json:"claims"`
	Lost       int               `json:"military_lost"`
	Sieges     int               `json:"sieges"`
	Defenses   int               `json:"defenses"`
	Destroyed  int               `json:"bases_destroyed"`
	Contests   int               `json:"contests"`
	Won        int               `json:"contests_won"`
	Loot       economy.Inventory `json:"loot"`
	FamineMS   int64             `json:"famine_ms"`
}
type tally struct {
	Score
	HungryAt time.Time
}

func (s *tally) endFamine(at time.Time) {
	if !s.HungryAt.IsZero() {
		s.FamineMS += max(0, at.Sub(s.HungryAt).Milliseconds())
		s.HungryAt = time.Time{}
	}
}
func (i *GameInstance) score(user string) *tally {
	for n, u := range i.private.Lineup.Users {
		if u == user && user != "" {
			return &i.private.Scores[n]
		}
	}
	return nil
}
func (i *GameInstance) recordFight(r BattleResult) {
	for n, u := range r.Users {
		s := i.score(u)
		if s == nil {
			continue
		}
		s.Lost += r.Losses[n]
		if r.Kind == "siege" {
			if n == 0 {
				s.Sieges++
				for j, q := range r.Loot {
					s.Loot[j] += q
				}
				if i.gameplay[r.Users[1]].BaseHP() == 0 {
					s.Destroyed++
				}
			} else {
				s.Defenses++
			}
		} else {
			s.Contests++
			if r.Winner == u {
				s.Won++
			}
		}
	}
}

type Standing struct {
	User string `json:"user_id"`
	Team int    `json:"team_id"`
	Rank int    `json:"rank"`
	Score
}
type Settlement struct {
	RoomType     string        `json:"room_type,omitempty"`
	ID           string        `json:"completion_id"`
	Mode         string        `json:"game_mode"`
	Winner       int           `json:"winner_team_id"`
	WinnerID     string        `json:"winner_id,omitempty"`
	Duration     int64         `json:"duration_ms"`
	Players      []Standing    `json:"players"`
	Eliminations []Elimination `json:"eliminations"`
}

// Only actual base destructions remove a seat. Disconnect, starvation and
// temporary inactivity never enter this list.
func (i *GameInstance) winnerTeam() int {
	l := i.private.Lineup
	if l.Mode == "" || len(i.private.Eliminations) == 0 {
		return 0
	}
	var order []string
	for _, e := range i.private.Eliminations {
		order = append(order, e.User)
	}
	return l.Winner(order)
}
func (i *GameInstance) freeze(winner int) error {
	p := &i.private
	l := p.Lineup
	now := time.UnixMilli(p.Eliminations[len(p.Eliminations)-1].At).UTC()
	result := Settlement{RoomType: p.RoomType, ID: "game-completion:" + i.id, Mode: l.Mode, Winner: winner, Duration: max(0, now.Sub(i.createdAt).Milliseconds()), Eliminations: p.Eliminations}
	result.Players = make([]Standing, l.Len())
	for j, u := range l.Users[:l.Len()] {
		team := l.Team(u)
		rank := 1
		if team != winner {
			rank = 2
			if l.Mode == "solo" {
				for n, e := range p.Eliminations {
					if e.User == u {
						rank = len(result.Players) - n
					}
				}
			}
		} else if l.Mode == "solo" {
			result.WinnerID = u
		}
		s := p.Scores[j]
		s.endFamine(now)
		result.Players[j] = Standing{u, team, rank, s.Score}
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	i.completion = Completion{CompletionID: result.ID, InstanceID: i.id, RoomID: i.roomID, CompletedAt: now, Settlement: string(raw)}
	i.state = StateFinishing
	i.updatedAt = now
	return nil
}
