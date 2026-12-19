package router

import (
	"encoding/json"
	"gateway/internal/client/userdata"
	"net/http"
	"slices"
)

type cosmetic struct {
	Kind string `json:"kind"`
	ID   int    `json:"cosmeticId"`
}
type cosmetics []cosmetic

func (items cosmetics) allows(kind string, id int) bool {
	return id == 0 || slices.Contains(items, cosmetic{kind, id})
}

func ownedCosmetics(w http.ResponseWriter, r *http.Request, users *userdata.Client) (cosmetics, bool) {
	id, ok := currentPlayer(w, r, users)
	if !ok {
		return nil, false
	}
	rows, err := users.ListCosmetics(r.Context(), id)
	if err != nil {
		playerError(w, err)
		return nil, false
	}
	items := make(cosmetics, 0, len(rows))
	for _, row := range rows {
		if row.GetCosmeticId() <= 0 || row.Kind == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return nil, false
		}
		items = append(items, cosmetic{row.Kind, int(row.CosmeticId)})
	}
	return items, true
}

func cosmeticList(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct{}
		if !decodePost(w, r, &in) {
			return
		}
		items, ok := ownedCosmetics(w, r, users)
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}
