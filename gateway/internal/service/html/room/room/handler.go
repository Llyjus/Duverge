package room

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	gameclient "gateway/internal/client/game"
	"gateway/internal/middleware"
	"gateway/internal/service/html/httpidempotency"
	"gateway/internal/service/html/port"
	serverresponse "gateway/internal/service/html/serverResponse"
	coreidempotency "gateway/internal/service/httpidempotency"
	gen "gateway/proto/room/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
)

type RoomService interface {
	GetRoomInfo(context.Context, *gen.GetRoomInfoRequest) (*gen.GetRoomInfoResponse, error)
	JoinRoom(context.Context, *gen.JoinRoomRequest) (*gen.JoinRoomResponse, error)
	LeaveRoom(context.Context, *gen.LeaveRoomRequest) (*gen.LeaveRoomResponse, error)
	StartGame(context.Context, *gen.StartGameRequest) (*gen.StartGameResponse, error)
}

type LobbyService interface {
	LobbyAction(context.Context, *gen.LobbyActionRequest) (*gen.LobbyActionResponse, error)
}

type Handler struct {
	game        *gameclient.Client
	rooms       RoomService
	messageIDs  port.MessageIDGenerator
	idempotency *coreidempotency.Coordinator
	retention   coreidempotency.Retention
}

func NewHandler(rooms RoomService, messageIDs port.MessageIDGenerator, games ...*gameclient.Client) *Handler {
	var game *gameclient.Client
	if len(games) > 0 {
		game = games[0]
	}
	var coordinator *coreidempotency.Coordinator
	if store, ok := messageIDs.(coreidempotency.Store); ok {
		coordinator = coreidempotency.NewCoordinator(store)
	}
	return &Handler{game: game, rooms: rooms, messageIDs: messageIDs, idempotency: coordinator, retention: coreidempotency.RetentionFromEnv()}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fmt.Println("Received room request")
	var req struct {
		Type   string `json:"type"`
		RoomID string `json:"roomId"`
	}
	var raw json.RawMessage
	dec := json.NewDecoder(r.Body)
	if dec.Decode(&raw) != nil || dec.Decode(new(any)) != io.EOF || json.Unmarshal(raw, &req) != nil {
		coreidempotency.Write(w, coreidempotency.Response{Status: http.StatusBadRequest, Body: []byte("Invalid request body\n"), ContentType: "text/plain; charset=utf-8"})
		return
	}
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		writeText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	switch req.Type {
	case "getRoomInfo":
		res, err := getRoomInfo(h.rooms, r.Context(), req.RoomID)
		if err != nil {
			writeText(w, http.StatusInternalServerError, "Error occurred while getting room")
		} else if res.GetUserIds() == nil {
			writeText(w, http.StatusUnauthorized, "Invalid room ID")
		} else {
			coreidempotency.Write(w, coreidempotency.JSONResponse(http.StatusOK, serverresponse.GetRoomInfoResponse{Success: true, RoomID: res.UserIds,
				RoomType: res.RoomType, GameMode: res.GameMode, Teams: res.Teams, MaximumSize: res.MaximumSize, Status: res.Status, HostID: res.HostId, Prepared: res.Prepared, Swaps: res.Swaps, Invites: res.Invites, GameInstanceID: res.GameInstanceId}))
		}
	case "setMode":
		var action struct {
			RoomID   string `json:"roomId"`
			GameMode string `json:"game_mode"`
		}
		if json.Unmarshal(raw, &action) != nil || action.RoomID == "" || (action.GameMode != "solo" && action.GameMode != "duo") {
			writeText(w, http.StatusBadRequest, "Invalid mode request")
			return
		}
		service, ok := h.rooms.(LobbyService)
		if !ok {
			writeText(w, http.StatusServiceUnavailable, "Lobby unavailable")
			return
		}
		h.runMutation(w, r, userID, req.Type, action, func(messageID string) (coreidempotency.Response, error) {
			res, err := service.LobbyAction(r.Context(), &gen.LobbyActionRequest{RoomId: action.RoomID, UserId: userID, MessageId: messageID, Action: req.Type, GameMode: action.GameMode})
			if err != nil {
				return coreidempotency.Response{}, err
			}
			if !res.GetResult() {
				return textResponse(http.StatusForbidden, "Lobby action rejected"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.LobbyActionResponse{Result: true}), nil
		}, "Error occurred while changing mode")
	case "joinRoom":
		var join struct {
			RoomID string `json:"roomId"`
			TeamID int32  `json:"team_id,omitempty"`
		}
		if json.Unmarshal(raw, &join) != nil || join.TeamID < 0 || join.TeamID > 2 {
			writeText(w, http.StatusBadRequest, "Invalid team")
			return
		}
		h.runMutation(w, r, userID, req.Type, join, func(messageID string) (coreidempotency.Response, error) {
			result, callErr := joinRoom(h.rooms, r.Context(), req.RoomID, userID, messageID, join.TeamID)
			if callErr != nil {
				return coreidempotency.Response{}, callErr
			}
			if !result {
				return textResponse(http.StatusUnauthorized, "Failed to join room"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.JoinRoomResponse{Result: true}), nil
		}, "Error occurred while joining room")
	case "leaveRoom":
		h.runMutation(w, r, userID, req.Type, struct {
			RoomID string `json:"roomId"`
		}{req.RoomID}, func(messageID string) (coreidempotency.Response, error) {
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
		var start struct {
			Type      string          `json:"type"`
			RoomID    string          `json:"roomId"`
			SessionID string          `json:"sessionId"`
			Mode      json.RawMessage `json:"game_mode"`
		}
		strict := json.NewDecoder(bytes.NewReader(raw))
		strict.DisallowUnknownFields()
		var mode string
		if strict.Decode(&start) != nil || (start.Mode != nil && (json.Unmarshal(start.Mode, &mode) != nil || (mode != "solo" && mode != "duo"))) {
			writeText(w, http.StatusBadRequest, "Invalid start request")
			return
		}
		if h.game == nil {
			writeText(w, http.StatusServiceUnavailable, "Game unavailable")
			return
		}
		h.runMutation(w, r, userID, req.Type, struct {
			RoomID string `json:"roomId"`
			Mode   string `json:"game_mode,omitempty"`
		}{req.RoomID, mode}, func(messageID string) (coreidempotency.Response, error) {
			result, callErr := startGame(h.rooms, r.Context(), req.RoomID, userID, messageID, mode)
			if status.Code(callErr) == codes.InvalidArgument || status.Code(callErr) == codes.FailedPrecondition {
				return textResponse(http.StatusBadRequest, "Invalid game mode or room roster"), nil
			}
			if callErr != nil {
				return coreidempotency.Response{}, callErr
			}
			if result == nil || !result.GetResult() {
				return textResponse(http.StatusUnauthorized, "Failed to start game"), nil
			}
			if result.GetGameInstanceId() == "" {
				return textResponse(http.StatusBadGateway, "Room did not provide instance ID"), nil
			}
			if err := h.game.StartRoomInstance(r.Context(), req.RoomID, result); err != nil {
				return textResponse(http.StatusServiceUnavailable, "Game start failed; check room before starting again"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.StartGameResponse{Result: true, GameInstanceID: result.GetGameInstanceId()}), nil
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
		func() (string, error) { return h.messageIDs.GenerateMessageID(r.Context()) },
		call,
		func(error) coreidempotency.Response {
			return textResponse(http.StatusInternalServerError, errorMessage)
		},
	)
}

func textResponse(status int, body string) coreidempotency.Response {
	return coreidempotency.Response{Status: status, ContentType: "text/plain; charset=utf-8", Body: []byte(body + "\n")}
}

func writeText(w http.ResponseWriter, status int, body string) {
	coreidempotency.Write(w, textResponse(status, body))
}
