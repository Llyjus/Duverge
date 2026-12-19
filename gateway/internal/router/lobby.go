package router

import (
	"encoding/json"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
)

type lobbyProfile struct {
	Gold                  *int64 `json:"gold"`
	Ore                   *int64 `json:"ore"`
	PlayerID              string `json:"playerId"`
	Level                 int32  `json:"level"`
	Experience            int32  `json:"experience"`
	ExperienceToNextLevel *int32 `json:"experienceToNextLevel"`
	RankedPoints          int32  `json:"rankedPoints"`
	RankedPosition        *int32 `json:"rankedPosition"`
	SoloLeaguePoints      int32  `json:"soloLeaguePoints"`
	DuoLeaguePoints       int32  `json:"duoLeaguePoints"`
}

func playerError(w http.ResponseWriter, err error) {
	switch status.Code(err) {
	case codes.NotFound:
		w.WriteHeader(http.StatusNotFound)
	case codes.InvalidArgument:
		w.WriteHeader(http.StatusBadRequest)
	case codes.DeadlineExceeded:
		w.WriteHeader(http.StatusGatewayTimeout)
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}

func lobbyMe(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		account, ok := middleware.UserIDFromContext(r.Context())
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// No client-provided player selector is accepted for private data.
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		var body *struct{}
		if err := dec.Decode(&body); err != io.EOF && (err != nil || body == nil || dec.Decode(new(any)) != io.EOF) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if users == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		id, err := users.ResolvePlayerID(r.Context(), account)
		if err != nil {
			playerError(w, err)
			return
		}
		p, err := users.GetPlayerProgress(r.Context(), id)
		if err != nil {
			playerError(w, err)
			return
		}
		profile := lobbyProfile{
			PlayerID: id, Level: p.Level, Experience: p.Experience, ExperienceToNextLevel: p.ExperienceToNextLevel,
			RankedPoints: p.RankedPoints, RankedPosition: p.RankedPosition, SoloLeaguePoints: p.SoloLeaguePoints, DuoLeaguePoints: p.DuoLeaguePoints,
		}
		// Keep the lobby available during wallet outages. Unknown balances are never shown as zero.
		if balance, err := users.GetBalance(r.Context(), id); err == nil {
			profile.Gold = &balance.Gold
			profile.Ore = &balance.Ore
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(profile)
	}
}

func walletBalance(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct{}
		if !decodePost(w, r, &input) {
			return
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		balance, err := users.GetBalance(r.Context(), id)
		if err != nil {
			playerError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{"gold": balance.Gold, "ore": balance.Ore})
	}
}
