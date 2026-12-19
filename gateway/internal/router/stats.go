package router

import (
	"encoding/json"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	"io"
	"net/http"
)

type publicStanding struct {
	PlayerID string `json:"playerId"`
	TeamID   int32  `json:"teamId"`
	Rank     int32  `json:"rank"`
}
type recentMatch struct {
	RoomType     string           `json:"roomType"`
	GameMode     string           `json:"gameMode"`
	EndedAtUnix  int64            `json:"endedAtUnix"`
	Rank         int32            `json:"rank"`
	TeamID       int32            `json:"teamId"`
	WinnerTeamID int32            `json:"winnerTeamId"`
	Players      []publicStanding `json:"players"`
}

func playerStats(users *userdata.Client, history bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var input struct {
			PlayerID string `json:"playerId"`
			Offset   int32  `json:"offset"`
			Limit    int32  `json:"limit"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Offset < 0 || input.Offset > 1000000 || input.Limit < 0 || input.Limit > 20 || (!history && (input.Offset != 0 || input.Limit != 0)) || (input.PlayerID != "" && !publicPlayerID.MatchString(input.PlayerID)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if users == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx := r.Context()
		id := input.PlayerID
		if id == "" {
			account, ok := middleware.UserIDFromContext(ctx)
			if !ok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var err error
			id, err = users.ResolvePlayerID(ctx, account)
			if err != nil {
				playerError(w, err)
				return
			}
		} else if _, err := users.ResolveAccountID(ctx, id); err != nil {
			playerError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if !history {
			p, err := users.GetPlayerProgress(ctx, id)
			if err != nil {
				playerError(w, err)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"playerId": id, "rankedPoints": p.RankedPoints, "rankedPosition": p.RankedPosition})
			return
		}
		if input.Limit == 0 {
			input.Limit = 10
		}
		rows, err := users.RecentMatches(ctx, id, input.Offset, input.Limit)
		if err != nil {
			playerError(w, err)
			return
		}
		matches := make([]recentMatch, 0, len(rows))
		for _, row := range rows {
			m := recentMatch{RoomType: row.RoomType, GameMode: row.GameMode, EndedAtUnix: row.EndedAtUnix, Rank: row.Rank, TeamID: row.TeamId, WinnerTeamID: row.WinnerTeamId}
			for _, p := range row.Players {
				m.Players = append(m.Players, publicStanding{p.PlayerId, p.TeamId, p.Rank})
			}
			matches = append(matches, m)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"playerId": id, "recentMatches": matches})
	}
}
