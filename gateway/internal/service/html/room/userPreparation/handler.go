package userpreparation

import (
	"context"
	"encoding/json"
	"fmt"
	"gateway/internal/service/html/port"
	serverresponse "gateway/internal/service/html/serverResponse"
	"net/http"

	gen "gateway/proto/room/gen"
)

type RoomService interface {
	SetPreparation(context.Context, *gen.SetPreparationRequest) (*gen.SetPreparationResponse, error)
}

type Handler struct {
	rooms    RoomService
	sessions interface {
		port.UserIDLookup
		port.MessageIDGenerator
	}
}

func NewHandler(rooms RoomService, sessions interface {
	port.UserIDLookup
	port.MessageIDGenerator
}) *Handler {
	return &Handler{rooms: rooms, sessions: sessions}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fmt.Println("Received room request")

	// Decode the request body into a struct
	var req struct {
		Type         string `json:"type"`
		SessionID    string `json:"sessionId"`
		RoomID       string `json:"roomId"`
		TargetStatus bool   `json:"targetStatus"`
	}
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	userId, err := h.sessions.GetUserIDFromSessionID(r.Context(), req.SessionID)
	if err != nil {
		http.Error(w, "Error occurred while fetching user ID", http.StatusInternalServerError)
		return
	}

	switch req.Type {

	case "setPreparation":
		var res bool
		res, err = setPreparation(h.rooms, h.sessions, r.Context(), req.RoomID, userId, req.TargetStatus)

		if err != nil {
			http.Error(w, "Error occurred while getting room", http.StatusInternalServerError)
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
