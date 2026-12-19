package router

import (
	"encoding/json"
	"gateway/internal/adapter/redisstore"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	"gateway/internal/service/html/httpidempotency"
	core "gateway/internal/service/httpidempotency"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"net/http"
	"strings"
)

func decodePost(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(target) != nil || dec.Decode(new(any)) != io.EOF {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func currentPlayer(w http.ResponseWriter, r *http.Request, users *userdata.Client) (string, bool) {
	account, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return "", false
	}
	if users == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return "", false
	}
	id, err := users.ResolvePlayerID(r.Context(), account)
	if err != nil {
		playerError(w, err)
		return "", false
	}
	return id, true
}

func friendList(users *userdata.Client, db *redis.Client, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Offset   int32 `json:"offset"`
			Limit    int32 `json:"limit"`
			Outgoing bool  `json:"outgoing"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		if in.Offset < 0 || in.Offset > 1000000 || in.Limit < 0 || in.Limit > 20 || (in.Outgoing && kind != "incoming") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Limit == 0 {
			in.Limit = 20
		}
		listKind := kind
		if kind == "presence" {
			listKind = "friends"
		}
		if in.Outgoing {
			listKind = "outgoing"
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		if db == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ctx := r.Context()
		ids, err := users.ListFriends(ctx, id, listKind, in.Offset, in.Limit)
		if err != nil {
			playerError(w, err)
			return
		}
		entries := make([]friendEntry, 0, len(ids))
		keys := make([]string, 0, 2*len(ids))
		for _, other := range ids {
			account, err := users.ResolveAccountID(ctx, other)
			if err != nil {
				playerError(w, err)
				return
			}
			entry := directoryEntry{PlayerID: other}
			if kind != "presence" {
				entry, err = readDirectoryEntry(ctx, users, db, account, other)
				if err != nil {
					playerError(w, err)
					return
				}
			}
			entries = append(entries, friendEntry{directoryEntry: entry})
			if listKind == "friends" {
				keys = append(keys, "user_status:"+account, "session_account:"+account)
			}
		}
		if len(keys) > 0 {
			values, err := db.MGet(ctx, keys...).Result()
			if err != nil {
				playerError(w, err)
				return
			}
			for i := range entries {
				account := strings.TrimPrefix(keys[2*i], "user_status:")
				entries[i].Status = friendStatus(account, values[2*i], values[2*i+1])
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if kind == "presence" {
			items := make([]presenceItem, 0, len(entries))
			for _, e := range entries {
				items = append(items, presenceItem{PlayerID: e.PlayerID, Status: e.Status})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": entries})
	}
}

func friendChange(users *userdata.Client, store *redisstore.HTTPStore, operation string) http.HandlerFunc {
	coordinator := core.NewCoordinator(store)
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			TargetID string `json:"targetId"`
			Accept   *bool  `json:"accept"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		if !publicPlayerID.MatchString(in.TargetID) || (operation == "respond") != (in.Accept != nil) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		if id == in.TargetID {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		action := operation
		if operation == "respond" {
			action = "reject"
			if *in.Accept {
				action = "accept"
			}
		}
		httpidempotency.Execute(w, r, coordinator, "friends:"+id, action, in, core.RetentionFromEnv().Authenticated,
			func() (string, error) { return store.GenerateMessageID(r.Context()) },
			func(string) (core.Response, error) {
				err := users.ChangeFriend(r.Context(), id, in.TargetID, action)
				switch status.Code(err) {
				case codes.OK:
					return core.JSONResponse(http.StatusOK, map[string]bool{"success": true}), nil
				case codes.InvalidArgument:
					return core.JSONResponse(http.StatusBadRequest, map[string]bool{"success": false}), nil
				case codes.FailedPrecondition:
					return core.JSONResponse(http.StatusConflict, map[string]bool{"success": false}), nil
				default:
					return core.Response{}, err
				}
			}, func(error) core.Response { return core.Response{Status: http.StatusServiceUnavailable} })
	}
}

type friendEntry struct {
	directoryEntry
	Status int `json:"status"`
}
type presenceItem struct {
	PlayerID string `json:"playerId"`
	Status   int    `json:"status"`
}

// Ordinals follow LobbyView.Presence. Never expose a session or room ID.
func friendStatus(account string, raw, session any) int {
	key, ok := session.(string)
	if !ok || !strings.HasPrefix(key, "session:") || len(key) == len("session:") {
		return 0
	}
	var p struct {
		User       string `json:"user_id"`
		Status     string `json:"status"`
		Room       string `json:"room_id"`
		Connection string `json:"connection_status"`
	}
	text, ok := raw.(string)
	if !ok || json.Unmarshal([]byte(text), &p) != nil || (p.User != "" && p.User != account) || p.Connection == "disconnected" {
		return 0
	}
	switch {
	case p.Status == "in_lobby" && p.Room == "", p.Status == "in_room" && p.Room != "":
		return 1
	case p.Status == "in_game" && p.Room != "":
		return 2
	default:
		return 0
	}
}
