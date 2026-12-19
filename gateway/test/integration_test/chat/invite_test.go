package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type chatIDs struct{}

func (chatIDs) ResolvePlayerID(_ context.Context, account string) (string, error) {
	if account == "internal-a" {
		return "111111111111", nil
	}
	return "", protocol.ErrNotFound
}
func (chatIDs) ResolveAccountID(_ context.Context, id string) (string, error) {
	if id == "222222222222" {
		return "internal-b", nil
	}
	return "", protocol.ErrNotFound
}

func TestPrivateInvitation(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	manager := connection.NewConnectionManager()
	manager.Identities = chatIDs{}
	manager.PersistPrivate = func(_ context.Context, id, from, to, kind, content string, at int64) error {
		if id == "" || at <= 0 || from != "internal-a" || to != "internal-b" {
			return protocol.ErrInvalidMessage
		}
		return nil
	}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	sender := &connection.Session{UserID: "internal-a", AuthStatus: true}
	recipient := connection.NewSession(conn, time.Second)
	recipient.UserID = "internal-b"
	recipient.AuthStatus = true
	for _, s := range []*connection.Session{sender, recipient} {
		manager.Add(s)
		cache.Set("session_account:"+s.UserID, "session:"+s.ConnectionID)
	}
	const lobby = `{"status":"in_lobby"}`
	const waiting = `{"status":"in_room","room_id":"12345"}`
	const room = `{"roomId":"12345","status":"waiting","room_type":"league","maximumSize":2,"hosterId":"internal-a","userIds":["internal-a"],"invites":["internal-b"]}`
	const modern = `{"type":"private","data":{"id_kind":"player","to":"222222222222","type":"room_invite","content":"Duverge:room:1:league:12345"}}`
	const legacy = `{"type":"private","data":{"to":"internal-b","type":"text","content":"Duverge:room:1:league:12345"}}`
	const key = "invite:v1:12345:internal-b"
	const sent = "invite:sent:v1:12345:internal-a"
	cache.Set("user_status:internal-a", waiting)
	cache.Set("user_status:internal-b", lobby)
	cache.Set("room:12345", room)
	send := func(raw string) error { return HandleChat(sender, manager, db, t.Context(), []byte(raw)) }
	reject := func(raw string) {
		t.Helper()
		err := send(raw)
		if !errors.Is(err, protocol.ErrForbidden) && !errors.Is(err, protocol.ErrInvalidMessage) {
			t.Fatalf("expected rejection: %v", err)
		}
		if cache.Exists(key) || cache.Exists(sent) {
			t.Fatal("issued invalid invitation")
		}
	}
	for _, bad := range []string{
		strings.Replace(room, "waiting", "searching", 1),
		strings.Replace(room, "league", "custom", 1),
		strings.Replace(room, `"maximumSize":2`, `"maximumSize":1`, 1),
		strings.Replace(room, `"hosterId":"internal-a"`, `"hosterId":"other"`, 1),
		strings.Replace(room, `"userIds":["internal-a"]`, `"userIds":["other"]`, 1),
		strings.Replace(room, "internal-b", "other", 1),
	} {
		cache.Set("room:12345", bad)
		reject(modern)
		reject(legacy)
	}
	cache.Set("room:12345", room)
	reject(strings.Replace(modern, "12345", "01234", 1))
	reject(strings.Replace(legacy, "12345", "54321", 1))
	reject(strings.Replace(modern, "222222222222", "internal-b", 1))
	sender.AuthStatus = false
	reject(legacy)
	sender.AuthStatus = true
	cache.Set("user_status:internal-b", waiting)
	reject(modern)
	cache.Set("user_status:internal-b", lobby)
	cache.Del("session_account:internal-b")
	reject(legacy)
	cache.Set("session_account:internal-b", "session:"+recipient.ConnectionID)

	receive := func(raw string) protocol.ChatPost {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- send(raw) }()
		peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		packet, err := connection.ReadMessage(peer)
		if err != nil {
			t.Fatal(err)
		}
		if err = <-done; err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, "id_kind") && strings.Contains(string(packet), "internal-") {
			t.Fatal("exposed account")
		}
		var envelope struct {
			Data protocol.ChatPost `json:"data"`
		}
		if err = json.Unmarshal(packet, &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data
	}
	for _, raw := range []string{modern, legacy} {
		post := receive(raw)
		if raw == modern && (post.IDKind != "player" || post.SenderID != "111111111111" || post.Type != "room_invite") {
			t.Fatal(post)
		}
		if raw == legacy && (post.IDKind != "" || post.SenderID != "internal-a" || post.Type != "text") {
			t.Fatal(post)
		}
		if val, err := cache.Get(key); err != nil || val != "internal-a" || cache.TTL(key) != 30*time.Second || cache.TTL(sent) != 30*time.Second || !db.SIsMember(t.Context(), sent, "internal-b").Val() {
			t.Fatal("missing invitation or reverse index")
		}
		cache.FastForward(30 * time.Second)
		if cache.Exists(key) || cache.Exists(sent) {
			t.Fatal("expired invitation survived")
		}
	}
	text := strings.Replace(strings.Replace(modern, "room_invite", "text", 1), "Duverge:room:1:league:12345", "hello", 1)
	if post := receive(text); post.Content != "hello" || post.SenderID != "111111111111" || cache.Exists(key) {
		t.Fatal(post)
	}
	cache.Set("user_status:internal-a", `{"status":"in_game","room_id":"12345"}`)
	reject(text)
	cache.Set("user_status:internal-a", waiting)
	peer.Close()
	if err := send(modern); err == nil || cache.Exists(key) || cache.Exists(sent) {
		t.Fatal("failed delivery left invitation", err)
	}
}
