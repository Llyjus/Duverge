package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"room/internal/entity"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil && !errors.Is(err, redis.ErrClosed) {
			t.Errorf("close Redis client: %v", err)
		}
	})
	return client
}

func storeJSON(t *testing.T, client *redis.Client, key string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s: %v", key, err)
	}
	if err := client.Set(context.Background(), key, data, 0).Err(); err != nil {
		t.Fatalf("store %s: %v", key, err)
	}
}

func loadRoom(t *testing.T, client *redis.Client, roomID string) entity.Room {
	t.Helper()
	data, err := client.Get(context.Background(), "room:"+roomID).Bytes()
	if err != nil {
		t.Fatalf("load room %s: %v", roomID, err)
	}
	var room entity.Room
	if err := json.Unmarshal(data, &room); err != nil {
		t.Fatalf("decode room %s: %v", roomID, err)
	}
	return room
}

func loadUserStatus(t *testing.T, client *redis.Client, userID string) entity.UserStatus {
	t.Helper()
	data, err := client.Get(context.Background(), "user_status:"+userID).Bytes()
	if err != nil {
		t.Fatalf("load user status %s: %v", userID, err)
	}
	var status entity.UserStatus
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatalf("decode user status %s: %v", userID, err)
	}
	return status
}
