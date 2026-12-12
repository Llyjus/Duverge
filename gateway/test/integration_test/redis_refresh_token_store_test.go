package integrationtest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"gateway/internal/adapter/redisstore"
	"gateway/internal/service/auth"
)

func TestRedisRefreshTokenStoreCreateLookupRotateAndRevokeProtocol(t *testing.T) {
	addr := startRefreshTokenRedisProtocolStub(t)
	client := newTestRedisClient(addr)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewRefreshTokenStore(client)

	now := time.Now().UTC()
	record := auth.RefreshTokenRecord{
		Hash: strings.Repeat("a", 64), AccountID: "account", SessionID: "session", DeviceID: "device", FamilyID: "family",
		AccessTokenID: "access-jti", AccessTokenExpiresAt: now.Add(15 * time.Minute),
		CreatedAt: now, ExpiresAt: now.Add(auth.RefreshTokenLifetime), Status: auth.RefreshTokenActive,
	}
	if err := store.Create(context.Background(), record); err != nil {
		t.Fatalf("Create() error=%v", err)
	}
	loaded, err := store.Lookup(context.Background(), record.Hash)
	if err != nil || loaded.AccountID != record.AccountID || loaded.FamilyID != record.FamilyID || loaded.Status != auth.RefreshTokenActive {
		t.Fatalf("Lookup()=(%+v,%v), want original active record", loaded, err)
	}
	session, err := store.GetSession(context.Background(), "session", "account")
	if err != nil || session.DeviceID != "device" {
		t.Fatalf("GetSession()=(%+v,%v)", session, err)
	}
	if _, err := store.GetSession(context.Background(), "session", "wrong-account"); err == nil {
		t.Fatal("GetSession() accepted a different account")
	}
	if _, err := store.GetSession(context.Background(), "missing-session", "account"); err == nil {
		t.Fatal("GetSession() accepted a missing session")
	}
	bound, err := store.HasAccessToken(context.Background(), "session", "access-jti")
	if err != nil || !bound {
		t.Fatalf("HasAccessToken()=(%v,%v), want bound", bound, err)
	}
	if bound, err := store.HasAccessToken(context.Background(), "session", "missing-jti"); err != nil || bound {
		t.Fatalf("HasAccessToken(missing)=(%v,%v), want false", bound, err)
	}
	byAccess, err := store.GetSessionByAccessToken(context.Background(), "access-jti")
	if err != nil || byAccess.SessionID != "session" {
		t.Fatalf("GetSessionByAccessToken()=(%+v,%v)", byAccess, err)
	}
	if _, err := store.GetSessionByAccessToken(context.Background(), "missing-jti"); err == nil {
		t.Fatal("GetSessionByAccessToken() accepted an unknown JTI")
	}
	if _, err := store.GetSessionByAccessToken(context.Background(), "revoked-jti"); !errors.Is(err, auth.ErrLoginSessionInactive) {
		t.Fatalf("GetSessionByAccessToken(revoked) error=%v, want inactive", err)
	}
	sessions, err := store.ListSessions(context.Background(), "account")
	if err != nil || len(sessions) != 1 || sessions[0].SessionID != "session" {
		t.Fatalf("ListSessions()=(%+v,%v)", sessions, err)
	}
	emptySessions, err := store.ListSessions(context.Background(), "empty-account")
	if err != nil || len(emptySessions) != 0 {
		t.Fatalf("ListSessions(empty account)=(%+v,%v), want empty", emptySessions, err)
	}
	next := record
	next.Hash = strings.Repeat("b", 64)
	next.CreatedAt = now.Add(time.Second)
	next.ExpiresAt = next.CreatedAt.Add(auth.RefreshTokenLifetime)
	rotation, err := store.Rotate(context.Background(), record.Hash, next, next.CreatedAt)
	if err != nil || rotation != auth.RefreshRotationSuccess {
		t.Fatalf("Rotate()=(%v,%v), want success", rotation, err)
	}
	revoked, found, err := store.Revoke(context.Background(), next.Hash, now)
	if err != nil || !found || revoked.AccountID != "account" || revoked.SessionID != "session" {
		t.Fatalf("Revoke()=(%+v,%v,%v), want account/session record", revoked, found, err)
	}
}

// The test Redis peer exercises go-redis Script.Run request/response handling.
// Atomic state transitions themselves are covered by the RefreshTokenStore fakes.
func startRefreshTokenRedisProtocolStub(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				for {
					command, err := readRESPCommand(reader)
					if err != nil {
						return
					}
					if len(command) == 0 {
						_, _ = fmt.Fprint(conn, "-ERR empty command\r\n")
						continue
					}
					switch strings.ToUpper(command[0]) {
					case "EVALSHA":
						_, _ = fmt.Fprint(conn, "-NOSCRIPT script not loaded\r\n")
					case "EVAL":
						script := command[1]
						switch {
						case strings.Contains(script, "local family_key = ARGV[1] .. family_id"):
							writeRESPBulk(conn, `{"found":true,"account_id":"account","session_id":"session"}`)
						default:
							_, _ = fmt.Fprint(conn, ":1\r\n")
						}
					case "HGETALL":
						if strings.Contains(command[1], "missing-session") {
							_, _ = fmt.Fprint(conn, "*0\r\n")
							continue
						}
						sessionStatus := "active"
						if strings.Contains(command[1], "session-revoked") {
							sessionStatus = "revoked"
						}
						fields := []string{
							"account_id", "account", "session_id", "session", "device_id", "device", "family_id", "family",
							"token_family_id", "family", "refresh_token_hash", strings.Repeat("a", 64),
							"created_at", fmt.Sprint(time.Now().Add(-time.Second).UnixMilli()),
							"expires_at", fmt.Sprint(time.Now().Add(auth.RefreshTokenLifetime).UnixMilli()),
							"status", sessionStatus,
						}
						_, _ = fmt.Fprintf(conn, "*%d\r\n", len(fields))
						for _, value := range fields {
							writeRESPBulk(conn, value)
						}
					case "GET":
						if strings.Contains(command[1], "missing-jti") {
							_, _ = fmt.Fprint(conn, "$-1\r\n")
							continue
						}
						if strings.Contains(command[1], "revoked-jti") {
							writeRESPBulk(conn, "session-revoked")
							continue
						}
						writeRESPBulk(conn, "session")
					case "EXISTS":
						if strings.Contains(command[1], "missing-jti") {
							_, _ = fmt.Fprint(conn, ":0\r\n")
						} else {
							_, _ = fmt.Fprint(conn, ":1\r\n")
						}
					case "ZREMRANGEBYSCORE", "ZADD", "ZREM", "PEXPIRE":
						_, _ = fmt.Fprint(conn, ":1\r\n")
					case "ZRANGEBYSCORE":
						if strings.Contains(command[1], "empty-account") {
							_, _ = fmt.Fprint(conn, "*0\r\n")
							continue
						}
						_, _ = fmt.Fprint(conn, "*1\r\n")
						writeRESPBulk(conn, "session")
					default:
						_, _ = fmt.Fprintf(conn, "-ERR unsupported command %q\r\n", command[0])
					}
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return listener.Addr().String()
}

func writeRESPBulk(conn net.Conn, value string) {
	_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(value), value)
}
