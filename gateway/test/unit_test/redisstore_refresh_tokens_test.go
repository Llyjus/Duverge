package unittest

import (
	"context"
	"testing"
	"time"

	"gateway/internal/adapter/redisstore"
	"gateway/internal/service/auth"
	"github.com/redis/go-redis/v9"
)

func TestRedisRefreshTokenStoreReportsUnavailableRedis(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 20 * time.Millisecond, ReadTimeout: 20 * time.Millisecond, WriteTimeout: 20 * time.Millisecond})
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewRefreshTokenStore(client)
	now := time.Now().UTC()
	record := auth.RefreshTokenRecord{
		Hash: auth.HashRefreshToken("test-token"), AccountID: "account", SessionID: "session", DeviceID: "device", FamilyID: "family",
		CreatedAt: now, ExpiresAt: now.Add(auth.RefreshTokenLifetime), Status: auth.RefreshTokenActive,
	}
	if err := store.Create(context.Background(), record); err == nil {
		t.Fatal("Create() error=nil, want Redis failure")
	}
	if _, err := store.Lookup(context.Background(), record.Hash); err == nil {
		t.Fatal("Lookup() error=nil, want Redis failure")
	}
	if _, err := store.GetSession(context.Background(), "session", "account"); err == nil {
		t.Fatal("GetSession() error=nil, want Redis failure")
	}
	if _, err := store.HasAccessToken(context.Background(), "session", "jti"); err == nil {
		t.Fatal("HasAccessToken() error=nil, want Redis failure")
	}
	if _, err := store.GetSessionByAccessToken(context.Background(), "jti"); err == nil {
		t.Fatal("GetSessionByAccessToken() error=nil, want Redis failure")
	}
	if _, err := store.ListSessions(context.Background(), "account"); err == nil {
		t.Fatal("ListSessions() error=nil, want Redis failure")
	}
	if _, err := store.Rotate(context.Background(), record.Hash, record, now); err == nil {
		t.Fatal("Rotate() error=nil, want Redis failure")
	}
	if _, _, err := store.Revoke(context.Background(), record.Hash, now); err == nil {
		t.Fatal("Revoke() error=nil, want Redis failure")
	}
}

func TestRedisRefreshTokenStoreRejectsMissingClientOrIdentity(t *testing.T) {
	var store *redisstore.RefreshTokenStore
	if _, err := store.GetSession(context.Background(), "sid", "account"); err == nil {
		t.Fatal("GetSession() error=nil for nil store")
	}
	if got, err := store.HasAccessToken(context.Background(), "sid", "jti"); err != nil || got {
		t.Fatalf("HasAccessToken()=(%v,%v), want false,nil", got, err)
	}
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 20 * time.Millisecond})
	t.Cleanup(func() { _ = client.Close() })
	store = redisstore.NewRefreshTokenStore(client)
	if got, err := store.HasAccessToken(context.Background(), "", "jti"); err != nil || got {
		t.Fatalf("empty-session HasAccessToken()=(%v,%v)", got, err)
	}
	if got, err := store.HasAccessToken(context.Background(), "sid", ""); err != nil || got {
		t.Fatalf("empty-jti HasAccessToken()=(%v,%v)", got, err)
	}
	if _, err := store.GetSessionByAccessToken(context.Background(), ""); err == nil {
		t.Fatal("GetSessionByAccessToken() accepted empty JTI")
	}
}
