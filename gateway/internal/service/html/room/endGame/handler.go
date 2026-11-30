package endGame

import (
	"context"
	"encoding/json"
	"fmt"
	"gateway/internal/service/html/port"
	serverresponse "gateway/internal/service/html/serverResponse"
	"net/http"

	gen "gateway/proto/room/gen"
)

// not called by user, called by game service when game ends

type RoomService interface {
	EndGame(context.Context, *gen.EndGameRequest) (*gen.EndGameResponse, error)
}

type Handler struct {
	rooms    RoomService
	sessions port.MessageIDGenerator
}

func NewHandler(rooms RoomService, sessions port.MessageIDGenerator) *Handler {
	return &Handler{rooms: rooms, sessions: sessions}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fmt.Println("Received room request")

	// Decode the request body into a struct
	var req struct {
		Type   string `json:"type"`
		RoomID string `json:"roomId"`
	}
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	switch req.Type {

	case "endGame":
		var res bool
		res, err = EndGame(h.rooms, h.sessions, r.Context(), req.RoomID)

		if err != nil {
			http.Error(w, "Error occurred while ending game", http.StatusInternalServerError)
			return
		}

		response := serverresponse.SetPreparationResponse{
			Status: res,
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)

	default:

		http.Error(w, "Invalid request type", http.StatusBadRequest)
	}
}
