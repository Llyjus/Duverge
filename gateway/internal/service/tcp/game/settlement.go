package game

import (
	"encoding/json"

	"gateway/internal/service/tcp/connection"
	pb "gateway/proto/game/gen"
)

func deliverSettlement(manager *connection.ConnectionManager, b *pb.Broadcast) {
	if !validSettlement(b) {
		return
	}
	body := frame("", output{Type: b.Topic, Instance: b.InstanceId, State: b.Payload})
	if len(body) > connection.MaxMessageSize {
		return
	}
	for _, user := range b.TargetUserIds {
		if s, ok := manager.Get(user); ok {
			s.QueueSettlement(b.InstanceId, body)
		}
	}
}

// Validate the entire audience before sending any player results.
func validSettlement(b *pb.Broadcast) bool {
	if b.InstanceId == "" || b.ToAllPlayers || len(b.TargetUserIds) < 2 || len(b.TargetUserIds) > 4 {
		return false
	}
	var result struct {
		Completion string `json:"completion_id"`
		Mode       string `json:"game_mode"`
		Winner     int    `json:"winner_team_id"`
		Players    []struct {
			User string `json:"user_id"`
			Team int    `json:"team_id"`
			Rank int    `json:"rank"`
		} `json:"players"`
		Eliminations []json.RawMessage `json:"eliminations"`
	}
	if json.Unmarshal(b.Payload, &result) != nil || result.Completion != "game-completion:"+b.InstanceId ||
		(result.Mode != "solo" && result.Mode != "duo") || len(result.Players) != len(b.TargetUserIds) || result.Mode == "duo" && len(result.Players) != 4 || result.Eliminations == nil {
		return false
	}
	roster := make(map[string]bool, 4)
	winnerFound := false
	for _, p := range result.Players {
		if p.User == "" || roster[p.User] || p.Rank < 1 || p.Rank > len(result.Players) {
			return false
		}
		roster[p.User] = true
		if p.Team == result.Winner && p.Rank == 1 {
			winnerFound = true
		}
	}
	for _, user := range b.TargetUserIds {
		if !roster[user] {
			return false
		}
		delete(roster, user)
	}
	return winnerFound
}
