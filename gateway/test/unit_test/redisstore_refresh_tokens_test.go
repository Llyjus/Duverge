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
		Hash: auth.HashRefreshToken("test-token"), AccountID: "account", FamilyID: "family",
		CreatedAt: now, ExpiresAt: now.Add(auth.RefreshTokenLifetime), Status: auth.RefreshTokenActive,
	}
	if err := store.Create(context.Background(), record); err == nil {
		t.Fatal("Create() error=nil, want Redis failure")
	}
	if _, err := store.Lookup(context.Background(), record.Hash); err == nil {
		t.Fatal("Lookup() error=nil, want Redis failure")
	}
	if _, err := store.Rotate(context.Background(), record.Hash, record, now); err == nil {
		t.Fatal("Rotate() error=nil, want Redis failure")
	}
	if _, _, err := store.Revoke(context.Background(), record.Hash, now); err == nil {
		t.Fatal("Revoke() error=nil, want Redis failure")
	}
}
