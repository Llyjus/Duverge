package chat

import (
	"errors"
	"testing"

	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestRoomChatRejectsInvalidPresence(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	sender := &connection.Session{UserID: "u", ConnectionID: "current", AuthStatus: true}
	manager := connection.NewConnectionManager()
	for _, tc := range []struct{ name, key, value string }{
		{"replaced socket", "session_account:u", "session:new"},
		{"different room", "user_status:u", `{"room_id":"other"}`},
		{"offline status", "user_status:u", `{"room_id":"r","connection_status":"disconnected"}`},
		{"removed", "room:r", `{"roomId":"r","userIds":["other"]}`},
		{"offline member", "room:r", `{"roomId":"r","userIds":["u"],"disconnectedUserIds":["u"]}`},
		{"corrupt room", "room:r", "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache.Set("session_account:u", "session:current")
			cache.Set("user_status:u", `{"room_id":"r"}`)
			cache.Set("room:r", `{"roomId":"r","userIds":["u"]}`)
			cache.Set(tc.key, tc.value)
			if err := roomChat(db, manager, t.Context(), "r", sender, "text", "hello"); !errors.Is(err, protocol.ErrForbidden) {
				t.Fatalf("expected forbidden, got %v", err)
			}
		})
	}
}
