package integrationtest

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"gateway/internal/service/auth"
	"github.com/redis/go-redis/v9"
)

func TestRoomMembersAreReadFromRedisAndMalformedDataIsRejected(t *testing.T) {
	client := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()

	if err := client.Set(ctx, "room:room-1", `{"userIds":["alice","bob"]}`, 0).Err(); err != nil {
		t.Fatalf("seed room: %v", err)
	}
	ids, err := auth.GetUserIDsFromRoomID(client, ctx, "room-1")
	if err != nil || len(ids) != 2 || ids[0] != "alice" || ids[1] != "bob" {
		t.Fatalf("GetUserIDsFromRoomID() = (%v, %v), want [alice bob]", ids, err)
	}

	if err := client.Set(ctx, "room:broken", `{invalid`, 0).Err(); err != nil {
		t.Fatalf("seed malformed room: %v", err)
	}
	if _, err := auth.GetUserIDsFromRoomID(client, ctx, "broken"); err == nil {
		t.Fatal("GetUserIDsFromRoomID() error = nil for malformed JSON")
	}
	if _, err := auth.GetUserIDsFromRoomID(client, ctx, "missing"); err == nil {
		t.Fatal("GetUserIDsFromRoomID() error = nil for missing room")
	}
}

func TestUserStatusCreationAndRenewal(t *testing.T) {
	client := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()

	if err := auth.UserStatusCreation(client, ctx, "alice"); err != nil {
		t.Fatalf("UserStatusCreation() error = %v", err)
	}
	statusJSON, err := client.Get(ctx, "user_status:alice").Result()
	if err != nil {
		t.Fatalf("read user status: %v", err)
	}
	var status struct {
		UserID string `json:"user_id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(statusJSON), &status); err != nil {
		t.Fatalf("decode status JSON: %v", err)
	}
	if status.UserID != "alice" || status.Status != "in_lobby" {
		t.Fatalf("user status = %+v, want alice in_lobby", status)
	}
	if err := auth.RenewUserStatus(client, ctx, "alice"); err != nil {
		t.Fatalf("RenewUserStatus() error = %v", err)
	}
}

func TestUserStatusOperationsReturnRedisErrors(t *testing.T) {
	client := newUnavailableRedisClient()
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()

	if err := auth.UserStatusCreation(client, ctx, "alice"); err == nil {
		t.Fatal("UserStatusCreation() error = nil, want Redis failure")
	}
	if err := auth.RenewUserStatus(client, ctx, "alice"); err == nil {
		t.Fatal("RenewUserStatus() error = nil, want Redis failure")
	}
}

func newUnavailableRedisClient() *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		MaxRetries:   -1,
		DialTimeout:  100 * time.Millisecond,
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
	})
}
