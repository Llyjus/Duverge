package router

import (
	"encoding/json"
	"gateway/internal/client/userdata"
	gen "gateway/proto/userdata/gen"
	"net/http"
)

func chatHistory(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Peer   string `json:"peerId"`
			After  *int64 `json:"after"`
			Before *int64 `json:"before"`
			Limit  int32  `json:"limit"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		var cursor int64
		if in.After != nil {
			cursor = *in.After
		}
		if in.Before != nil {
			if in.After != nil || in.Peer == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			cursor = *in.Before
		}
		if cursor < 0 || in.Limit < 0 || in.Limit > 100 || (in.Peer != "" && !publicPlayerID.MatchString(in.Peer)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Limit == 0 {
			in.Limit = 50
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		var rows []*gen.PrivatePost
		var err error
		if in.Before != nil {
			rows, err = users.OlderPrivate(r.Context(), &gen.OlderPage{PlayerId: id, PeerId: in.Peer, Before: cursor, Limit: in.Limit + 1})
		} else {
			rows, err = users.PrivateHistory(r.Context(), &gen.ChatPage{PlayerId: id, PeerId: in.Peer, After: cursor, Limit: in.Limit + 1})
		}
		if err != nil {
			playerError(w, err)
			return
		}
		more := len(rows) > int(in.Limit)
		if more {
			rows = rows[:in.Limit]
		}
		items := make([]map[string]any, 0, len(rows))
		next := cursor
		for _, v := range rows {
			items = append(items, privatePost(v))
			next = v.Cursor
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "nextCursor": next, "hasMore": more})
	}
}

func chatRead(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Peer    string `json:"peerId"`
			Through int64  `json:"through"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		if !publicPlayerID.MatchString(in.Peer) || in.Through <= 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id, ok := currentPlayer(w, r, users)
		if !ok {
			return
		}
		changed, err := users.ReadPrivate(r.Context(), &gen.ChatRead{PlayerId: id, PeerId: in.Peer, Through: in.Through})
		if err != nil {
			playerError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int32{"changed": changed})
	}
}

func privatePost(v *gen.PrivatePost) map[string]any {
	return map[string]any{"cursor": v.Cursor, "messageId": v.MessageId, "senderId": v.SenderId, "recipientId": v.RecipientId, "type": v.Type, "content": v.Content, "sentAtUnixMillis": v.SentAtUnixMillis, "read": v.Read}
}

func chatConversations(users *userdata.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Before int64 `json:"before"`
			Limit  int32 `json:"limit"`
		}
		if !decodePost(w, r, &in) {
			return
		}
		if in.Before < 0 || in.Limit < 0 || in.Limit > 100 {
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
		inbox, err := users.Conversations(r.Context(), &gen.ConversationPage{PlayerId: id, Before: in.Before, Limit: in.Limit + 1})
		if err != nil {
			playerError(w, err)
			return
		}
		rows := inbox.Items
		more := len(rows) > int(in.Limit)
		if more {
			rows = rows[:in.Limit]
		}
		items := make([]map[string]any, 0, len(rows))
		next := in.Before
		for _, row := range rows {
			items = append(items, map[string]any{"peerId": row.PeerId, "unreadCount": row.UnreadCount, "latest": privatePost(row.Latest)})
			next = row.Latest.Cursor
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"totalUnreadCount": inbox.TotalUnreadCount, "items": items, "nextCursor": next, "hasMore": more})
	}
}
