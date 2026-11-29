package service

import (
	"context"
	"errors"
	"testing"

	"room/internal/entity"
	"room/internal/service"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestHandleDisconnectValidatesIdentityAndIgnoresStaleOrInactiveUsers(t *testing.T) {
	tests := []struct {
		name      string
		userID    string
		sessionID string
		wantCode  codes.Code
	}{
		{name: "missing user", userID: "", sessionID: "session", wantCode: codes.InvalidArgument},
		{name: "missing session", userID: "user", sessionID: "", wantCode: codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := service.HandleDisconnect(context.Background(), newTestRedis(t), tt.userID, tt.sessionID)
			if status.Code(err) != tt.wantCode {
				t.Fatalf("HandleDisconnect() code = %s, want %s", status.Code(err), tt.wantCode)
			}
		})
	}

	t.Run("stale session", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "current")
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame,
		})
		if err := service.HandleDisconnect(context.Background(), client, "user", "old"); err != nil {
			t.Fatalf("HandleDisconnect(stale) error = %v", err)
		}
		if got := loadUserStatus(t, client, "user"); got.ConnectionStatus != "" {
			t.Fatalf("stale session changed current status: %+v", got)
		}
	})

	for _, state := range []string{"missing", entity.UserStatusInLobby, "unknown"} {
		t.Run("no-op "+state, func(t *testing.T) {
			client := newTestRedis(t)
			setSession(t, client, "user", "current")
			if state != "missing" {
				storeJSON(t, client, "user_status:user", entity.UserStatus{
					UserID: "user", Status: state,
				})
			}
			if err := service.HandleDisconnect(context.Background(), client, "user", "current"); err != nil {
				t.Fatalf("HandleDisconnect(%s) error = %v", state, err)
			}
		})
	}
}

func TestHandleDisconnectRemovesRoomMemberAndResolvesRoomWithoutStatusRoomID(t *testing.T) {
	client := newTestRedis(t)
	setSession(t, client, "guest", "session")
	storeJSON(t, client, "room:found-by-scan", entity.Room{
		RoomID: "found-by-scan", UserIDs: []string{"host", "guest"},
		HosterID: "host", Status: entity.RoomStatusWaiting,
	})
	storeJSON(t, client, "user_status:guest", entity.UserStatus{
		UserID: "guest", Status: entity.UserStatusInRoom,
	})

	if err := service.HandleDisconnect(context.Background(), client, "guest", "session"); err != nil {
		t.Fatalf("HandleDisconnect() error = %v", err)
	}
	if room := loadRoom(t, client, "found-by-scan"); len(room.UserIDs) != 1 || room.UserIDs[0] != "host" {
		t.Fatalf("room after disconnect = %+v", room)
	}
	assertRedisMissing(t, client, "user_status:guest")
}

func TestHandleDisconnectMarksGameMemberAndFallsBackIfRoomIsNoLongerInGame(t *testing.T) {
	t.Run("in-game member is preserved", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "session")
		storeJSON(t, client, "room:game", entity.Room{
			RoomID: "game", UserIDs: []string{"user"}, Status: entity.RoomStatusInGame,
		})
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame, RoomID: "game",
		})
		if err := service.HandleDisconnect(context.Background(), client, "user", "session"); err != nil {
			t.Fatalf("HandleDisconnect() error = %v", err)
		}
		status := loadUserStatus(t, client, "user")
		if status.ConnectionStatus != entity.UserConnectionStatusDisconnected {
			t.Fatalf("game user status = %+v", status)
		}
		if room := loadRoom(t, client, "game"); len(room.UserIDs) != 1 || len(room.DisconnectedUserIDs) != 1 {
			t.Fatalf("game room = %+v", room)
		}
	})

	t.Run("room transitioned back to waiting", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "session")
		storeJSON(t, client, "room:waiting", entity.Room{
			RoomID: "waiting", UserIDs: []string{"host", "user"},
			HosterID: "host", Status: entity.RoomStatusWaiting,
		})
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame, RoomID: "waiting",
		})
		if err := service.HandleDisconnect(context.Background(), client, "user", "session"); err != nil {
			t.Fatalf("HandleDisconnect() error = %v", err)
		}
		if room := loadRoom(t, client, "waiting"); len(room.UserIDs) != 1 || room.UserIDs[0] != "host" {
			t.Fatalf("waiting room after disconnect = %+v", room)
		}
		assertRedisMissing(t, client, "user_status:user")
	})

	t.Run("game status without room clears on no room lookup", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "session")
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInGame,
		})
		if err := service.HandleDisconnect(context.Background(), client, "user", "session"); err != nil {
			t.Fatalf("HandleDisconnect(status-only) error = %v", err)
		}
		status := loadUserStatus(t, client, "user")
		if status.ConnectionStatus != entity.UserConnectionStatusDisconnected {
			t.Fatalf("status-only disconnect = %+v", status)
		}
	})

	t.Run("in-room user without room reference clears status", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "session")
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInRoom,
		})
		if err := service.HandleDisconnect(context.Background(), client, "user", "session"); err != nil {
			t.Fatalf("HandleDisconnect(no room reference) error = %v", err)
		}
		assertRedisMissing(t, client, "user_status:user")
	})

	t.Run("in-room status racing with game start is retained as disconnected", func(t *testing.T) {
		client := newTestRedis(t)
		setSession(t, client, "user", "session")
		storeJSON(t, client, "room:race", entity.Room{
			RoomID: "race", UserIDs: []string{"user"}, Status: entity.RoomStatusInGame,
		})
		storeJSON(t, client, "user_status:user", entity.UserStatus{
			UserID: "user", Status: entity.UserStatusInRoom, RoomID: "race",
		})
		if err := service.HandleDisconnect(context.Background(), client, "user", "session"); err != nil {
			t.Fatalf("HandleDisconnect(game-start race) error = %v", err)
		}
		if got := loadUserStatus(t, client, "user"); got.Status != entity.UserStatusInGame ||
			got.ConnectionStatus != entity.UserConnectionStatusDisconnected {
			t.Fatalf("status after game-start race = %+v", got)
		}
		if got := loadRoom(t, client, "race"); len(got.UserIDs) != 1 || len(got.DisconnectedUserIDs) != 1 {
			t.Fatalf("room after game-start race = %+v", got)
		}
	})
}

func TestHandleDisconnectPropagatesRedisErrorsAndDeleteUserFallback(t *testing.T) {
	t.Run("closed Redis client", func(t *testing.T) {
		client := newTestRedis(t)
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		if err := service.HandleDisconnect(context.Background(), client, "user", "session"); err == nil {
			t.Fatal("HandleDisconnect(closed client) returned nil error")
		}
	})

	t.Run("missing user status returns Redis error", func(t *testing.T) {
		client := newTestRedis(t)
		storeJSON(t, client, "room:empty", entity.Room{
			RoomID: "empty", UserIDs: []string{},
		})
		err := service.DeleteUserFromRoom(client, "empty", "missing")
		if !errors.Is(err, redis.Nil) {
			t.Fatalf("DeleteUserFromRoom(missing status) error = %v, want redis.Nil", err)
		}
		if _, err := client.Get(context.Background(), "room:empty").Result(); err != nil {
			t.Fatalf("failed leave unexpectedly deleted room: %v", err)
		}
	})
}
