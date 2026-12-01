package redisstore

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestHTTPStoreRequiresHMACKeyForIdempotency(t *testing.T) {
	t.Setenv("HTTP_IDEMPOTENCY_HMAC_KEY", "")
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { _ = client.Close() })
	store := NewHTTPStore(client)
	if _, _, err := store.Begin(context.Background(), "user:alice", "key", "hash", time.Hour); err == nil {
		t.Fatal("Begin() accepted idempotency without an HMAC key")
	}
}
