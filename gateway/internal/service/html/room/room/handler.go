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
	roomhttp "gateway/internal/service/html/room"
	serverresponse "gateway/internal/service/html/serverResponse"
	coreidempotency "gateway/internal/service/httpidempotency"
	gen "gateway/proto/room/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
	"slices"
	"strings"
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
	identities  PlayerIdentities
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

	publicIDs := r.Header.Get("X-Duverge-IDs") == "player"
	if publicIDs && h.identities == nil {
		writeText(w, http.StatusServiceUnavailable, "Player IDs unavailable")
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
			swaps, invites := res.Swaps, res.Invites
			if !slices.Contains(res.UserIds, userID) {
				swaps = nil
				invites = nil
				if slices.Contains(res.Invites, userID) {
					invites = []string{userID}
				}
			}
			snapshot := serverresponse.GetRoomInfoResponse{Success: true, RoomID: res.UserIds, Users: res.UserIds, ActiveRoom: res.RoomId,
				RoomType: res.RoomType, GameMode: res.GameMode, Teams: res.Teams, MaximumSize: res.MaximumSize, Status: res.Status, HostID: res.HostId, Prepared: res.Prepared, Swaps: swaps, Invites: invites, GameInstanceID: res.GameInstanceId}
			if publicIDs && h.publicSnapshot(r.Context(), &snapshot) != nil {
				writeText(w, http.StatusServiceUnavailable, "Identity lookup unavailable")
				return
			}
			coreidempotency.Write(w, coreidempotency.JSONResponse(http.StatusOK, snapshot))
		}
	case "cancelSearch", "setMode", "chooseTeam", "requestSwap", "acceptSwap", "declineSwap", "inviteTeammate", "revokeInvite":
		var action lobbyAction
		if json.Unmarshal(raw, &action) != nil || !action.valid(req.Type) {
			writeText(w, http.StatusBadRequest, "Invalid lobby action")
			return
		}
		if publicIDs && action.TargetID != "" {
			target, err := h.identities.ResolveAccountID(r.Context(), action.TargetID)
			if err != nil {
				identityError(w, err)
				return
			}
			action.TargetID = target
		}
		service, ok := h.rooms.(LobbyService)
		if !ok {
			writeText(w, http.StatusServiceUnavailable, "Lobby unavailable")
			return
		}
		h.runMutation(w, r, userID, req.Type, action, func(messageID string) (coreidempotency.Response, error) {
			res, err := service.LobbyAction(r.Context(), &gen.LobbyActionRequest{RoomId: action.RoomID, UserId: userID, MessageId: messageID, Action: req.Type, GameMode: action.GameMode, TeamId: action.TeamID, TargetId: action.TargetID})
			if err != nil {
				return roomhttp.MutationError(err)
			}
			if !res.GetResult() {
				return textResponse(http.StatusForbidden, "Lobby action rejected"), nil
			}
			return coreidempotency.JSONResponse(http.StatusOK, serverresponse.LobbyActionResponse{Result: true}), nil
		}, "Error occurred during lobby action")
	case "joinRoom":
		var join struct {
			Inviter string `json:"inviter_id,omitempty"`
			RoomID  string `json:"roomId"`
			TeamID  int32  `json:"team_id,omitempty"`
		}
		if json.Unmarshal(raw, &join) != nil || join.TeamID < 0 || join.TeamID > 2 {
			writeText(w, http.StatusBadRequest, "Invalid team")
			return
		}
		if join.Inviter != "" && publicIDs {
			inviter, err := h.identities.ResolveAccountID(r.Context(), join.Inviter)
			if err != nil {
				identityError(w, err)
				return
			}
			join.Inviter = inviter
		}
		h.runMutation(w, r, userID, req.Type, join, func(messageID string) (coreidempotency.Response, error) {
			result, callErr := joinRoom(h.rooms, r.Context(), req.RoomID, userID, messageID, join.TeamID, join.Inviter)
			if callErr != nil {
				return roomhttp.MutationError(callErr)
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
				return roomhttp.MutationError(callErr)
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
				return roomhttp.MutationError(callErr)
			}
			if result == nil || !result.GetResult() {
				return textResponse(http.StatusUnauthorized, "Failed to start game"), nil
			}
			if result.Searching && result.GameInstanceId == "" {
				return coreidempotency.JSONResponse(http.StatusOK, serverresponse.StartGameResponse{Result: true, Searching: true}), nil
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
		func(err error) coreidempotency.Response {
			if status.Code(err) == codes.Unavailable {
				return textResponse(http.StatusServiceUnavailable, "Room dependency unavailable")
			}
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

type lobbyAction struct {
	RoomID   string `json:"roomId"`
	GameMode string `json:"game_mode"`
	TeamID   int32  `json:"team_id,omitempty"`
	TargetID string `json:"target_id,omitempty"`
}

func (a lobbyAction) valid(operation string) bool {
	if strings.TrimSpace(a.RoomID) == "" {
		return false
	}
	switch operation {
	case "cancelSearch":
		return a.GameMode == "" && a.TeamID == 0 && a.TargetID == ""
	case "setMode":
		return (a.GameMode == "solo" || a.GameMode == "duo") && a.TeamID == 0 && a.TargetID == ""
	case "chooseTeam":
		return (a.TeamID == 1 || a.TeamID == 2) && a.GameMode == "" && a.TargetID == ""
	default:
		return strings.TrimSpace(a.TargetID) != "" && a.TeamID == 0 && a.GameMode == ""
	}
}

func identityError(w http.ResponseWriter, err error) {
	switch status.Code(err) {
	case codes.NotFound, codes.InvalidArgument:
		writeText(w, http.StatusBadRequest, "Unknown player")
	default:
		writeText(w, http.StatusServiceUnavailable, "Identity lookup unavailable")
	}
}
