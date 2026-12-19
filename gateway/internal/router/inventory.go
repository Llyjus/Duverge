package router

import (
	"encoding/json"
	"gateway/internal/client/userdata"
	"net/http"
)

type inventoryItem struct {
	ID          string `json:"itemId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"iconKey"`
	Quantity    int64  `json:"quantity"`
	Rarity      int32  `json:"rarity"`
}

func inventoryList(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Offset int32 `json:"offset"`
			Limit  int32 `json:"limit"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		if in.Offset < 0 || in.Offset > 1000000 || in.Limit < 0 || in.Limit > 100 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Limit == 0 {
			in.Limit = 100
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		rows, err := users.ListInventory(r.Context(), id, in.Offset, in.Limit)
		if err != nil {
			playerError(w, err)
			return
		}
		items := make([]inventoryItem, 0, len(rows))
		for _, item := range rows {
			items = append(items, inventoryItem{ID: item.ItemId, Name: item.Name, Description: item.Description, Icon: item.IconKey, Quantity: item.Quantity, Rarity: item.Rarity})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}
