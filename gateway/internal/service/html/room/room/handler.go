package room

import (
	"context"
	"encoding/json"
	"fmt"
	"gateway/internal/service/html/httpidempotency"
	"gateway/internal/service/html/port"
	coreidempotency "gateway/internal/service/httpidempotency"
	serverresponse "gateway/internal/service/html/serverResponse"
	gen "gateway/proto/room/gen"
	"net/http"
)

type RoomService interface {
	GetRoomInfo(context.Context, *gen.GetRoomInfoRequest) (*gen.GetRoomInfoResponse, error)
	JoinRoom(context.Context, *gen.JoinRoomRequest) (*gen.JoinRoomResponse, error)
	LeaveRoom(context.Context, *gen.LeaveRoomRequest) (*gen.LeaveRoomResponse, error)
	StartGame(context.Context, *gen.StartGameRequest) (*gen.StartGameResponse, error)
}

type Handler struct {
	rooms       RoomService
	sessions    interface {
		port.UserIDLookup
		port.MessageIDGenerator
	}
	idempotency *coreidempotency.Coordinator
	retention   coreidempotency.Retention
}

func NewHandler(rooms RoomService, sessions interface {
	port.UserIDLookup
	port.MessageIDGenerator
}) *Handler {
	var coordinator *coreidempotency.Coordinator
	if store, ok := sessions.(coreidempotency.Store); ok {
		coordinator = coreidempotency.NewCoordinator(store)
	}
	return &Handler{rooms: rooms, sessions: sessions, idempotency: coordinator, retention: coreidempotency.RetentionFromEnv()}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fmt.Println("Received room request")
	var req struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionId"`
		RoomID    string `json:"roomId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		coreidempotency.Write(w, coreidempotency.Response{Status: http.StatusBadRequest, Body: []byte("Invalid request body\n"), ContentType: "text/plain; charset=utf-8"})
		return
	}
	userID, err := h.sessions.GetUserIDFromSessionID(r.Context(), req.SessionID)
	if err != nil {
		coreidempotency.Write(w, coreidempotency.Response{Status: http.StatusInternalServerError, Body: []byte("Error occurred while fetching user ID\n"), ContentType: "text/plain; charset=utf-8"})
		return
	}

	switch req.Type {
	case "getRoomInfo":
		res, err := getRoomInfo(h.rooms, r.Context(), req.RoomID)
		if err != nil {
			writeText(w, http.StatusInternalServerError, "Error occurred while getting room")
		} else if res == nil {
			writeText(w, http.StatusUnauthorized, "Invalid room ID")
		} else {
			coreidempotency.Write(w, coreidempotency.JSONResponse(http.StatusOK, serverresponse.GetRoomInfoResponse{Success: true, RoomID: res}))
		}
	case "joinRoom":
		h.runMutation(w, r, userID, req.Type, struct{ RoomID string `json:"roomId"` }{req.RoomID}, func(messageID string) (coreidempotency.Response, error) {
			result, callErr := joinRoom(h.rooms, r.Context(), req.RoomID, userID, messageID)
			if callErr != nil {
				return coreidempotency.Response{}, callErr
			}
			if !result {
				return textResponse(http.StatusUnauthorized, "Failed to join room"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.JoinRoomResponse{Result: true}), nil
		}, "Error occurred while joining room")
	case "leaveRoom":
		h.runMutation(w, r, userID, req.Type, struct{ RoomID string `json:"roomId"` }{req.RoomID}, func(messageID string) (coreidempotency.Response, error) {
			result, callErr := leaveRoom(h.rooms, r.Context(), req.RoomID, userID, messageID)
			if callErr != nil {
				return coreidempotency.Response{}, callErr
			}
			if !result {
				return textResponse(http.StatusUnauthorized, "Failed to leave room"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.LeaveRoomResponse{Result: true}), nil
		}, "Error occurred while leaving room")
	case "startGame":
		h.runMutation(w, r, userID, req.Type, struct{ RoomID string `json:"roomId"` }{req.RoomID}, func(messageID string) (coreidempotency.Response, error) {
			result, callErr := startGame(h.rooms, r.Context(), req.RoomID, userID, messageID)
			if callErr != nil {
				return coreidempotency.Response{}, callErr
			}
			if !result {
				return textResponse(http.StatusUnauthorized, "Failed to start game"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.StartGameResponse{Result: true}), nil
		}, "Error occurred while starting game")
	default:
		writeText(w, http.StatusBadRequest, "Invalid request type")
	}
}

func (h *Handler) runMutation(
	w http.ResponseWriter,
	r *http.Request,
	userID, operation string,
	payload any,
	call coreidempotency.Execute,
	errorMessage string,
) {
	httpidempotency.Execute(
		w, r, h.idempotency, "user:"+userID, operation, payload,
		h.retention.Authenticated,
		func() (string, error) { return h.sessions.GenerateMessageID(r.Context()) },
		call,
		func(error) coreidempotency.Response { return textResponse(http.StatusInternalServerError, errorMessage) },
	)
}

func textResponse(status int, body string) coreidempotency.Response {
	return coreidempotency.Response{Status: status, ContentType: "text/plain; charset=utf-8", Body: []byte(body + "\n")}
}

func writeText(w http.ResponseWriter, status int, body string) { coreidempotency.Write(w, textResponse(status, body)) }
