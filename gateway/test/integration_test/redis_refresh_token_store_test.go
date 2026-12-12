package integrationtest

import (
	"bufio"
	"context"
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
		Hash: strings.Repeat("a", 64), AccountID: "account", FamilyID: "family",
		CreatedAt: now, ExpiresAt: now.Add(auth.RefreshTokenLifetime), Status: auth.RefreshTokenActive,
	}
	if err := store.Create(context.Background(), record); err != nil {
		t.Fatalf("Create() error=%v", err)
	}
	loaded, err := store.Lookup(context.Background(), record.Hash)
	if err != nil || loaded.AccountID != record.AccountID || loaded.FamilyID != record.FamilyID || loaded.Status != auth.RefreshTokenActive {
		t.Fatalf("Lookup()=(%+v,%v), want original active record", loaded, err)
	}
	next := record
	next.Hash = strings.Repeat("b", 64)
	next.CreatedAt = now.Add(time.Second)
	next.ExpiresAt = next.CreatedAt.Add(auth.RefreshTokenLifetime)
	rotation, err := store.Rotate(context.Background(), record.Hash, next, next.CreatedAt)
	if err != nil || rotation != auth.RefreshRotationSuccess {
		t.Fatalf("Rotate()=(%v,%v), want success", rotation, err)
	}
	accountID, found, err := store.Revoke(context.Background(), next.Hash, now)
	if err != nil || !found || accountID != "account" {
		t.Fatalf("Revoke()=(%q,%v,%v), want account record", accountID, found, err)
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
							writeRESPBulk(conn, `{"found":true,"account_id":"account"}`)
						default:
							_, _ = fmt.Fprint(conn, ":1\r\n")
						}
					case "HGETALL":
						fields := []string{
							"account_id", "account", "family_id", "family",
							"created_at", fmt.Sprint(time.Now().Add(-time.Second).UnixMilli()),
							"expires_at", fmt.Sprint(time.Now().Add(auth.RefreshTokenLifetime).UnixMilli()),
							"status", "active",
						}
						_, _ = fmt.Fprintf(conn, "*%d\r\n", len(fields))
						for _, value := range fields {
							writeRESPBulk(conn, value)
						}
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
