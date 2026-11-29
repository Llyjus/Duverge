package service

import (
	"context"
	"errors"
	"testing"

	"room/internal/entity"
	"room/internal/operation"

	"github.com/redis/go-redis/v9"
)

func TestFindRoomIDByUserFoundFallbackMissingAndMalformed(t *testing.T) {
	client := newTestRedis(t)
	ctx := context.Background()

	storeJSON(t, client, "room:normal", entity.Room{
		RoomID: "normal", UserIDs: []string{"user"},
	})
	roomID, err := operation.FindRoomIDByUser(ctx, client, "user")
	if err != nil || roomID != "normal" {
		t.Fatalf("FindRoomIDByUser(found) = %q, %v", roomID, err)
	}

	storeJSON(t, client, "room:key-fallback", entity.Room{UserIDs: []string{"fallback-user"}})
	roomID, err = operation.FindRoomIDByUser(ctx, client, "fallback-user")
	if err != nil || roomID != "key-fallback" {
		t.Fatalf("FindRoomIDByUser(fallback key) = %q, %v", roomID, err)
	}

	roomID, err = operation.FindRoomIDByUser(ctx, client, "missing")
	if err != nil || roomID != "" {
		t.Fatalf("FindRoomIDByUser(missing) = %q, %v", roomID, err)
	}
	if err := client.Set(ctx, "room:invalid", "{", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.FindRoomIDByUser(ctx, client, "other"); err == nil {
		t.Fatal("FindRoomIDByUser(malformed room) returned nil error")
	}
}

func TestRemoveDisconnectedUserHandlesStaleMissingGameAndLobbyStates(t *testing.T) {
	ctx := context.Background()

	t.Run("stale session", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "old")
		if !errors.Is(err, operation.ErrStaleSession) {
			t.Fatalf("RemoveDisconnectedUser(stale) error = %v", err)
		}
	})

	t.Run("missing session", func(t *testing.T) {
		client := newTestRedis(t)
		err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "session")
		if !errors.Is(err, operation.ErrStaleSession) {
			t.Fatalf("RemoveDisconnectedUser(missing session) error = %v", err)
		}
	})

	t.Run("missing room clears status", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInRoom,
		})
		if err := operation.RemoveDisconnectedUser(ctx, client, "missing", "user", "current"); err != nil {
			t.Fatalf("RemoveDisconnectedUser(missing room) error = %v", err)
		}
		assertRedisMissing(t, client, "user_status:user")
	})

	t.Run("missing user is idempotent", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"other"}, Status: entity.RoomStatusWaiting,
		})
		if err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "current"); err != nil {
			t.Fatalf("RemoveDisconnectedUser(absent user) error = %v", err)
		}
	})

	t.Run("in-game user is retained", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"user"}, Status: entity.RoomStatusInGame,
		})
		err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "current")
		if !errors.Is(err, operation.ErrUserIsInGame) {
			t.Fatalf("RemoveDisconnectedUser(in game) error = %v", err)
		}
	})

	t.Run("removes member and disconnected marker", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"host", "user"},
			DisconnectedUserIDs: []string{"user", "user"}, Status: entity.RoomStatusWaiting,
		})
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInRoom, RoomID: "room",
		})
		if err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "current"); err != nil {
			t.Fatalf("RemoveDisconnectedUser() error = %v", err)
		}
		room := loadRoom(t, client, "room")
		if len(room.UserIDs) != 1 || room.UserIDs[0] != "host" || len(room.DisconnectedUserIDs) != 0 {
			t.Fatalf("room after disconnect = %+v", room)
		}
		assertRedisMissing(t, client, "user_status:user")
	})

	t.Run("empty room is removed", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"user"}, Status: entity.RoomStatusWaiting,
		})
		if err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "current"); err != nil {
			t.Fatalf("RemoveDisconnectedUser() error = %v", err)
		}
		assertRedisMissing(t, client, "room:room")
	})

	t.Run("malformed room data errors", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		if err := client.Set(ctx, "room:room", "{", 0).Err(); err != nil {
			t.Fatal(err)
		}
		if err := operation.RemoveDisconnectedUser(ctx, client, "room", "user", "current"); err == nil {
			t.Fatal("RemoveDisconnectedUser(malformed room) returned nil error")
		}
	})
}

func TestMarkUserDisconnectedValidatesAndPersistsState(t *testing.T) {
	ctx := context.Background()

	t.Run("stale session", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		err := operation.MarkUserDisconnected(ctx, client, "room", "user", "old")
		if !errors.Is(err, operation.ErrStaleSession) {
			t.Fatalf("MarkUserDisconnected(stale) error = %v", err)
		}
	})

	t.Run("waiting room is not in game", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"user"}, Status: entity.RoomStatusWaiting,
		})
		if err := operation.MarkUserDisconnected(ctx, client, "room", "user", "current"); !errors.Is(err, operation.ErrUserNotInGame) {
			t.Fatalf("MarkUserDisconnected(waiting room) error = %v", err)
		}
	})

	t.Run("user not a game member", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"other"}, Status: entity.RoomStatusInGame,
		})
		if err := operation.MarkUserDisconnected(ctx, client, "room", "user", "current"); !errors.Is(err, operation.ErrUserNotInGame) {
			t.Fatalf("MarkUserDisconnected(non-member) error = %v", err)
		}
	})

	t.Run("marks game member and is idempotent", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"user"}, Status: entity.RoomStatusInGame,
		})
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame, RoomID: "room",
		})
		if err := operation.MarkUserDisconnected(ctx, client, "room", "user", "current"); err != nil {
			t.Fatalf("MarkUserDisconnected() error = %v", err)
		}
		if status := loadUserStatus(t, client, "user"); status.ConnectionStatus != entity.UserConnectionStatusDisconnected {
			t.Fatalf("user status = %+v", status)
		}
		if room := loadRoom(t, client, "room"); len(room.DisconnectedUserIDs) != 1 || room.DisconnectedUserIDs[0] != "user" {
			t.Fatalf("room disconnected members = %v", room.DisconnectedUserIDs)
		}
		if err := operation.MarkUserDisconnected(ctx, client, "room", "user", "current"); err != nil {
			t.Fatalf("repeated MarkUserDisconnected() error = %v", err)
		}
		if room := loadRoom(t, client, "room"); len(room.DisconnectedUserIDs) != 1 {
			t.Fatalf("repeated disconnect duplicated member: %v", room.DisconnectedUserIDs)
		}
	})

	t.Run("does not duplicate existing room marker", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "room:room", entity.Room{
			RoomID: "room", UserIDs: []string{"user"},
			DisconnectedUserIDs: []string{"user"}, Status: entity.RoomStatusInGame,
		})
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame, RoomID: "room",
		})
		if err := operation.MarkUserDisconnected(ctx, client, "room", "user", "current"); err != nil {
			t.Fatalf("MarkUserDisconnected(existing room marker) error = %v", err)
		}
		if room := loadRoom(t, client, "room"); len(room.DisconnectedUserIDs) != 1 {
			t.Fatalf("existing room marker duplicated: %v", room.DisconnectedUserIDs)
		}
	})

	t.Run("status-only game member survives missing room", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame,
		})
		if err := operation.MarkUserDisconnected(ctx, client, "missing", "user", "current"); err != nil {
			t.Fatalf("MarkUserDisconnected(status only) error = %v", err)
		}
		status := loadUserStatus(t, client, "user")
		if status.RoomID != "missing" || status.ConnectionStatus != entity.UserConnectionStatusDisconnected {
			t.Fatalf("status-only update = %+v", status)
		}
	})

	t.Run("no room and no game status", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		if err := operation.MarkUserDisconnected(ctx, client, "missing", "user", "current"); !errors.Is(err, operation.ErrUserNotInGame) {
			t.Fatalf("MarkUserDisconnected(no state) error = %v", err)
		}
	})

	t.Run("malformed status errors", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		if err := client.Set(ctx, "user_status:user", "{", 0).Err(); err != nil {
			t.Fatal(err)
		}
		if err := operation.MarkUserDisconnected(ctx, client, "missing", "user", "current"); err == nil {
			t.Fatal("MarkUserDisconnected(malformed status) returned nil error")
		}
	})
}

func setSession(t *testing.T, client *redis.Client, userID, sessionID string) {
	t.Helper()
	if err := client.Set(context.Background(), "session_account:"+userID, "session:"+sessionID, 0).Err(); err != nil {
		t.Fatalf("set session: %v", err)
	}
}

func assertRedisMissing(t *testing.T, client *redis.Client, key string) {
	t.Helper()
	if _, err := client.Get(context.Background(), key).Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("key %q lookup error = %v, want redis.Nil", key, err)
	}
}
