package chat

import (
	"context"
	"errors"
	"testing"

	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestContactChatForbidden(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	m := connection.NewConnectionManager()
	s := &connection.Session{UserID: "a", ConnectionID: "old"}
	m.Add(s)
	m.ContactChat = func(context.Context, *connection.Session, string, protocol.PrivateChatMessage) error {
		t.Fatal("unexpected action")
		return nil
	}
	for _, tc := range []struct{ name, key, value string }{
		{"sender in lobby", "user_status:a", `{"status":"in_lobby"}`},
		{"recipient in lobby", "user_status:b", `{"status":"in_lobby"}`},
		{"cross match", "user_status:b", `{"status":"in_game","room_id":"other"}`},
		{"bad status", "user_status:b", "{}"},
		{"replaced", "session_account:a", "session:new"},
		{"not joined", "room:r", `{"roomId":"r","status":"in_game","gameInstanceId":"m","userIds":["a","b"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache.Set("session_account:a", "session:old")
			for _, user := range []string{"a", "b"} {
				cache.Set("user_status:"+user, `{"status":"in_game","room_id":"r"}`)
			}
			cache.Set(tc.key, tc.value)
			if err := HandleChat(s, m, db, t.Context(), []byte(`{"type":"private","data":{"to":"b","type":"text","content":"hello"}}`)); !errors.Is(err, protocol.ErrForbidden) {
				t.Fatal(err)
			}
		})
	}
	cache.Set("room:r", `{"roomId":"r","status":"in_game","userIds":["a","b"]}`)
	if err := roomChat(db, m, t.Context(), "r", s, "text", "secret"); !errors.Is(err, protocol.ErrForbidden) {
		t.Fatal(err)
	}
}
