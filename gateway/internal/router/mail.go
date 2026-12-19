package router

import (
	"encoding/json"
	"gateway/internal/adapter/redisstore"
	"gateway/internal/client/userdata"
	"gateway/internal/service/html/httpidempotency"
	core "gateway/internal/service/httpidempotency"
	gen "gateway/proto/userdata/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"strings"
)

func mailList(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			UnreadOnly bool  `json:"unreadOnly"`
			Offset     int32 `json:"offset"`
			Limit      int32 `json:"limit"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		if in.Offset < 0 || in.Offset > 1000000 || in.Limit < 0 || in.Limit > 100 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Limit == 0 {
			in.Limit = 20
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		rows, err := users.ListMail(r.Context(), &gen.MailPage{PlayerId: id, UnreadOnly: in.UnreadOnly, Offset: in.Offset, Limit: in.Limit})
		if err != nil {
			playerError(w, err)
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, v := range rows {
			items = append(items, map[string]any{
				"mailId": v.MailId, "title": v.Title, "sender": v.Sender, "sentAtUnix": v.SentAtUnix,
				"body": v.Body, "read": v.Read, "claimed": v.Claimed, "gold": v.Gold, "ore": v.Ore,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}

type mailSelection struct {
	IDs []string `json:"mailIds"`
	All bool     `json:"all"`
}

func (s mailSelection) valid() bool {
	if s.All {
		return len(s.IDs) == 0
	}
	if len(s.IDs) == 0 || len(s.IDs) > 100 {
		return false
	}
	seen := map[string]bool{}
	for _, id := range s.IDs {
		if strings.TrimSpace(id) == "" || len(id) > 36 || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func mailChange(users *userdata.Client, store *redisstore.HTTPStore, action string) http.HandlerFunc {
	coordinator := core.NewCoordinator(store)
	return func(w http.ResponseWriter, r *http.Request) {
		var in mailSelection
		if !decodePost(w, r, &in) {
			return
		}
		if !in.valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		ctx := r.Context()
		httpidempotency.Execute(w, r, coordinator, "mail:"+id, action, in, core.RetentionFromEnv().Authenticated,
			func() (string, error) { return store.GenerateMessageID(ctx) },
			func(string) (core.Response, error) {
				req := &gen.MailSelection{PlayerId: id, MailIds: in.IDs, All: in.All}
				var changed int32
				var err error
				switch action {
				case "claim":
					var result *gen.MailReward
					result, err = users.ClaimMail(ctx, req)
					if err == nil {
						return core.JSONResponse(http.StatusOK, map[string]any{
							"mailIds": append([]string{}, result.MailIds...), "gold": result.Gold, "ore": result.Ore,
							"balance": map[string]int64{"gold": result.BalanceGold, "ore": result.BalanceOre},
						}), nil
					}
				case "delete-read":
					changed, err = users.DeleteRead(ctx, req)
				case "read":
					changed, err = users.ReadMail(ctx, req)
				default:
					return core.Response{Status: http.StatusNotFound}, nil
				}
				if status.Code(err) == codes.InvalidArgument {
					return core.JSONResponse(http.StatusBadRequest, map[string]bool{"success": false}), nil
				}
				if err != nil {
					return core.Response{}, err
				}
				return core.JSONResponse(http.StatusOK, map[string]int32{"changed": changed}), nil
			}, func(error) core.Response { return core.Response{Status: http.StatusServiceUnavailable} })
	}
}
