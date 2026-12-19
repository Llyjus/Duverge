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

func TestPrivateArchiveFailureAndOfflinePermissions(t *testing.T) {
	server := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer db.Close()
	m := connection.NewConnectionManager()
	s := &connection.Session{UserID: "a", AuthStatus: true}
	m.Add(s)
	server.Set("session_account:a", "session:"+s.ConnectionID)
	server.Set("user_status:a", `{"status":"in_lobby"}`)
	failed := errors.New("archive unavailable")
	calls := 0
	m.PersistPrivate = func(_ context.Context, id, from, to, kind, content string, at int64) error {
		calls++
		if id == "" || id == "spoof" || at <= 1 || from != "a" || to != "b" || kind != "text" || content != "hello" {
			t.Fatal("untrusted archive input")
		}
		return failed
	}
	send := func() error {
		return HandleChat(s, m, db, t.Context(), []byte(`{"type":"private","data":{"to":"b","type":"text","content":"hello","message_id":"spoof","sent_at_unix_ms":1}}`))
	}
	if err := send(); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	for _, status := range []string{`{"status":"in_game","room_id":"r","connection_status":"disconnected"}`, `{}`, `{"status":"in_game","room_id":"r"}`} {
		server.Set("user_status:b", status)
		if err := send(); !errors.Is(err, protocol.ErrForbidden) {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal("unauthorized message persisted")
	}
}
