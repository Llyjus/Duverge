package user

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
	CreateRoom(context.Context, *gen.CreateRoomRequest) (*gen.CreateRoomResponse, error)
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
		Type      string `json:"type"`
		SessionID string `json:"sessionId"`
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

	case "createRoom":
		var res string
		res, err = createRoom(h.rooms, h.sessions, r.Context(), userId)

		if err != nil {
			http.Error(w, "Error occurred while getting room", http.StatusInternalServerError)
			return
		}

		if res != "" {
			response := serverresponse.CreateRoomResponse{
				RoomID: res,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		} else {
			http.Error(w, "Failed to create room", http.StatusUnauthorized)
		}

	default:

		http.Error(w, "Invalid request type", http.StatusBadRequest)
	}
}
