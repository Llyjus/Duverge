package userpreparation

import (
	"context"
	"encoding/json"
	"fmt"
	"gateway/internal/middleware"
	"gateway/internal/service/html/httpidempotency"
	"gateway/internal/service/html/port"
	roomhttp "gateway/internal/service/html/room"
	serverresponse "gateway/internal/service/html/serverResponse"
	coreidempotency "gateway/internal/service/httpidempotency"
	gen "gateway/proto/room/gen"
	"net/http"
)

type RoomService interface {
	SetPreparation(context.Context, *gen.SetPreparationRequest) (*gen.SetPreparationResponse, error)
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
	fmt.Println("Received room request")
	var req struct {
		Type         string `json:"type"`
		RoomID       string `json:"roomId"`
		TargetStatus bool   `json:"targetStatus"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeText(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Type != "setPreparation" {
		writeText(w, http.StatusBadRequest, "Invalid request type")
		return
	}
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		writeText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	httpidempotency.Execute(
		w, r, h.idempotency, "user:"+userID, req.Type,
		struct {
			RoomID       string `json:"roomId"`
			TargetStatus bool   `json:"targetStatus"`
		}{req.RoomID, req.TargetStatus},
		h.retention.Authenticated,
		func() (string, error) { return h.messageIDs.GenerateMessageID(r.Context()) },
		func(messageID string) (coreidempotency.Response, error) {
			result, callErr := setPreparation(h.rooms, r.Context(), req.RoomID, userID, req.TargetStatus, messageID)
			if callErr != nil {
				return roomhttp.MutationError(callErr)
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.SetPreparationResponse{Status: result}), nil
		},
		func(error) coreidempotency.Response {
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
