package game_test

import (
	"context"
	"gateway/internal/service/tcp/game"
	"testing"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestRejectMissingOrReplacedOwner(t *testing.T) {
	db := miniredis.RunT(t)
	store := redis.NewClient(&redis.Options{Addr: db.Addr()})
	defer store.Close()
	m := connection.NewConnectionManager()
	m.Claim = func(context.Context, string, string) (string, string, error) { return "", "", nil }
	s := &connection.Session{UserID: "u", ConnectionID: "current"}
	m.Add(s)
	game.Bind(m, store, &gameclient.Client{})
	db.Set("room:r", `{"status":"in_game","gameInstanceId":"i","userIds":["u"]}`)
	for _, owner := range []string{"", "session:replacement"} {
		if owner != "" {
			db.Set("session_account:u", owner)
		}
		err := m.Game(t.Context(), s, protocol.Message{Data: []byte(`{"type":"playerJoin","room_id":"r"}`)})
		if err == nil || err.Error() != "inactive connection" {
			t.Fatalf("owner %q: %v", owner, err)
		}
	}
}
