package user

import (
	"context"
	"encoding/json"
	"gateway/internal/middleware"
	"gateway/internal/service/html/httpidempotency"
	"gateway/internal/service/html/port"
	roomhttp "gateway/internal/service/html/room"
	serverresponse "gateway/internal/service/html/serverResponse"
	coreidempotency "gateway/internal/service/httpidempotency"
	gen "gateway/proto/room/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
)

type RoomService interface {
	CreateRoom(context.Context, *gen.CreateRoomRequest) (*gen.CreateRoomResponse, error)
}

type Handler struct {
	rooms       RoomService
	messageIDs  port.MessageIDGenerator
	idempotency *coreidempotency.Coordinator
	retention   coreidempotency.Retention
}

func NewHandler(rooms RoomService, messageIDs port.MessageIDGenerator) *Handler {
	var coordinator *coreidempotency.Coordinator
	if store, ok := messageIDs.(coreidempotency.Store); ok {
		coordinator = coreidempotency.NewCoordinator(store)
	}
	return &Handler{rooms: rooms, messageIDs: messageIDs, idempotency: coordinator, retention: coreidempotency.RetentionFromEnv()}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {

	var req struct {
		createOptions
		Type string `json:"type"`
	}
	dec := json.NewDecoder(r.Body)
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		writeText(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Type != "createRoom" {
		writeText(w, http.StatusBadRequest, "Invalid request type")
		return
	}
	switch req.RoomType {
	case "", "custom", "match", "ranked", "league":
	default:
		writeText(w, http.StatusBadRequest, "Invalid room type")
		return
	}
	if (req.GameMode != "" && req.GameMode != "solo" && req.GameMode != "duo") || req.TeamID < 0 || req.TeamID > 2 || (req.TeamID != 0 && req.GameMode != "duo") {
		writeText(w, http.StatusBadRequest, "Invalid room options")
		return
	}
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		writeText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	httpidempotency.Execute(
		w, r, h.idempotency, "user:"+userID, req.Type,
		req.createOptions, h.retention.Authenticated,
		func() (string, error) { return h.messageIDs.GenerateMessageID(r.Context()) },
		func(messageID string) (coreidempotency.Response, error) {
			roomID, callErr := createRoom(h.rooms, r.Context(), userID, messageID, req.createOptions)
			if callErr != nil {
				return roomhttp.MutationError(callErr)
			}
			if roomID == "" {
				return textResponse(http.StatusUnauthorized, "Failed to create room"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.CreateRoomResponse{RoomID: roomID}), nil
		},
		func(err error) coreidempotency.Response {
			if status.Code(err) == codes.Unavailable {
				return textResponse(http.StatusServiceUnavailable, "Room dependency unavailable")
			}
			return textResponse(http.StatusInternalServerError, "Error occurred while getting room")
		},
	)
}

func textResponse(status int, body string) coreidempotency.Response {
	return coreidempotency.Response{Status: status, ContentType: "text/plain; charset=utf-8", Body: []byte(body + "\n")}
}

func writeText(w http.ResponseWriter, status int, body string) {
	coreidempotency.Write(w, textResponse(status, body))
}
