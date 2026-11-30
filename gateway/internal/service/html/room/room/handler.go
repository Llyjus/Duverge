package room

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
	GetRoomInfo(context.Context, *gen.GetRoomInfoRequest) (*gen.GetRoomInfoResponse, error)
	JoinRoom(context.Context, *gen.JoinRoomRequest) (*gen.JoinRoomResponse, error)
	LeaveRoom(context.Context, *gen.LeaveRoomRequest) (*gen.LeaveRoomResponse, error)
	StartGame(context.Context, *gen.StartGameRequest) (*gen.StartGameResponse, error)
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
		RoomID    string `json:"roomId"`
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

	case "getRoomInfo":
		var res []string
		res, err = getRoomInfo(h.rooms, r.Context(), req.RoomID)

		if err != nil {
			http.Error(w, "Error occurred while getting room", http.StatusInternalServerError)
			return
		}

		if res != nil {
			response := serverresponse.GetRoomInfoResponse{
				Success: true,
				RoomID:  res,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		} else {
			http.Error(w, "Invalid room ID", http.StatusUnauthorized)
		}

	case "joinRoom":
		var res bool
		res, err = joinRoom(h.rooms, h.sessions, r.Context(), req.RoomID, userId)

		if err != nil {
			http.Error(w, "Error occurred while joining room", http.StatusInternalServerError)
			return
		}

		if res {
			response := serverresponse.JoinRoomResponse{
				Result: res,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		} else {
			http.Error(w, "Failed to join room", http.StatusUnauthorized)
		}

	case "leaveRoom":
		var res bool
		res, err = leaveRoom(h.rooms, h.sessions, r.Context(), req.RoomID, userId)

		if err != nil {
			http.Error(w, "Error occurred while leaving room", http.StatusInternalServerError)
			return
		}

		if res {
			response := serverresponse.LeaveRoomResponse{
				Result: res,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		} else {
			http.Error(w, "Failed to leave room", http.StatusUnauthorized)
		}

	case "startGame":
		var res bool
		res, err = startGame(h.rooms, h.sessions, r.Context(), req.RoomID, userId)

		if err != nil {
			http.Error(w, "Error occurred while starting game", http.StatusInternalServerError)
			return
		}

		if res {
			response := serverresponse.StartGameResponse{
				Result: res,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		} else {
			http.Error(w, "Failed to start game", http.StatusUnauthorized)
		}

	default:

		http.Error(w, "Invalid request type", http.StatusBadRequest)
	}
}
