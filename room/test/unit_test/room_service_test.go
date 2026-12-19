package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"room/internal/entity"
	"room/internal/service"

	"github.com/redis/go-redis/v9"
)

func TestCreateRoomStoresRoomAndHostStatus(t *testing.T) {
	client := newTestRedis(t)

	roomID, err := service.CreateRoom(client, "host-1")
	if err != nil {
		t.Fatalf("CreateRoom() error = %v", err)
	}
	if len(roomID) != 5 {
		t.Fatalf("room ID length = %d, want 5 (%q)", len(roomID), roomID)
	}
	for _, digit := range roomID {
		if digit < '0' || digit > '9' {
			t.Fatalf("room ID %q contains non-digit %q", roomID, digit)
		}
	}

	room := loadRoom(t, client, roomID)
	if room.RoomID != roomID || room.MaximumSize != 4 ||
		!reflect.DeepEqual(room.UserIDs, []string{"host-1"}) ||
		room.HosterID != "host-1" || room.Status != entity.RoomStatusWaiting {
		t.Fatalf("created room = %+v", room)
	}
	status := loadUserStatus(t, client, "host-1")
	if status.Status != entity.UserStatusInRoom || status.RoomID != roomID {
		t.Fatalf("host status = %+v", status)
	}
}

func TestGetRoomUsersFoundMissingAndMalformedData(t *testing.T) {
	client := newTestRedis(t)
	storeJSON(t, client, "room:present", entity.Room{UserIDs: []string{"a", "b"}})

	users, err := service.GetRoomUsers(client, "present")
	if err != nil || !reflect.DeepEqual(users, []string{"a", "b"}) {
		t.Fatalf("GetRoomUsers(existing) = %v, %v", users, err)
	}
	users, err = service.GetRoomUsers(client, "missing")
	if err != nil || users != nil {
		t.Fatalf("GetRoomUsers(missing) = %v, %v; want nil, nil", users, err)
	}
	if err := client.Set(context.Background(), "room:malformed", "{", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetRoomUsers(client, "malformed"); err == nil {
		t.Fatal("GetRoomUsers(malformed) returned nil error")
	}
}

func TestStartRoomGameRequiresHostWaitingRoomPreparedPlayersAndMinimumSize(t *testing.T) {
	tests := []struct {
		name string
		room entity.Room
		user string
		want string
	}{
		{
			name: "success",
			room: entity.Room{
				RoomID: "start-ok", UserIDs: []string{"host", "guest"},
				HosterID: "host", Prepared: []string{"host", "guest"},
				Status: entity.RoomStatusWaiting,
			},
			user: "host",
		},
		{
			name: "wrong host",
			room: entity.Room{
				RoomID: "start-host", UserIDs: []string{"host", "guest"},
				HosterID: "host", Prepared: []string{"host", "guest"},
				Status: entity.RoomStatusWaiting,
			},
			user: "guest",
			want: "only the hoster",
		},
		{
			name: "already started",
			room: entity.Room{
				RoomID: "start-state", UserIDs: []string{"host", "guest"},
				HosterID: "host", Prepared: []string{"host", "guest"},
				Status: entity.RoomStatusInGame,
			},
			user: "host",
			want: "already started",
		},
		{
			name: "not all prepared",
			room: entity.Room{
				RoomID: "start-prepared", UserIDs: []string{"host", "guest"},
				HosterID: "host", Prepared: []string{"host"},
				Status: entity.RoomStatusWaiting,
			},
			user: "host",
			want: "not all users are prepared",
		},
		{
			name: "only one player",
			room: entity.Room{
				RoomID: "start-one", UserIDs: []string{"host"},
				HosterID: "host", Prepared: []string{"host"},
				Status: entity.RoomStatusWaiting,
			},
			user: "host",
			want: "not enough players",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestRedis(t)
			storeJSON(t, client, "room:"+tt.room.RoomID, tt.room)

			err := service.StartRoomGame(client, tt.room.RoomID, tt.user)
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("StartRoomGame() error = %v, want containing %q", err, tt.want)
				}
				stored := loadRoom(t, client, tt.room.RoomID)
				if stored.Status != tt.room.Status {
					t.Fatalf("failed start changed room status to %q", stored.Status)
				}
				return
			}
			if err != nil {
				t.Fatalf("StartRoomGame() error = %v", err)
			}

			stored := loadRoom(t, client, tt.room.RoomID)
			if stored.Status != entity.RoomStatusInGame {
				t.Fatalf("room status = %q, want in_game", stored.Status)
			}
			for _, userID := range tt.room.UserIDs {
				status := loadUserStatus(t, client, userID)
				if status.Status != entity.UserStatusInGame || status.RoomID != tt.room.RoomID {
					t.Fatalf("user %q status = %+v", userID, status)
				}
			}
		})
	}
}

func TestStartRoomGameMissingRoomReturnsRedisError(t *testing.T) {
	err := service.StartRoomGame(newTestRedis(t), "missing", "host")
	if !errors.Is(err, redis.Nil) {
		t.Fatalf("StartRoomGame(missing) error = %v, want redis.Nil", err)
	}
}

func TestAddUserToRoomValidatesStatusRoomStateAndCapacity(t *testing.T) {
	tests := []struct {
		name       string
		userStatus entity.UserStatus
		room       entity.Room
		want       string
	}{
		{
			name: "success",
			userStatus: entity.UserStatus{
				UserID: "guest", Status: entity.UserStatusInLobby,
			},
			room: entity.Room{
				RoomID: "join-ok", MaximumSize: 2, UserIDs: []string{"host"},
				HosterID: "host", Status: entity.RoomStatusWaiting,
			},
		},
		{
			name: "user already in room",
			userStatus: entity.UserStatus{
				UserID: "guest", Status: entity.UserStatusInRoom,
			},
			room: entity.Room{
				RoomID: "join-status", MaximumSize: 2, UserIDs: []string{"host"},
				HosterID: "host", Status: entity.RoomStatusWaiting,
			},
			want: "already in a room",
		},
		{
			name: "room not waiting",
			userStatus: entity.UserStatus{
				UserID: "guest", Status: entity.UserStatusInLobby,
			},
			room: entity.Room{
				RoomID: "join-state", MaximumSize: 2, UserIDs: []string{"host"},
				HosterID: "host", Status: entity.RoomStatusInGame,
			},
			want: "already started or deleted",
		},
		{
			name: "room full",
			userStatus: entity.UserStatus{
				UserID: "guest", Status: entity.UserStatusInLobby,
			},
			room: entity.Room{
				RoomID: "join-full", MaximumSize: 1, UserIDs: []string{"host"},
				HosterID: "host", Status: entity.RoomStatusWaiting,
			},
			want: "room is full",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestRedis(t)
			storeJSON(t, client, "room:"+tt.room.RoomID, tt.room)
			storeJSON(t, client, "user_status:guest", tt.userStatus)

			err := service.AddUserToRoom(client, tt.room.RoomID, "guest")
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("AddUserToRoom() error = %v, want containing %q", err, tt.want)
				}
				if stored := loadRoom(t, client, tt.room.RoomID); len(stored.UserIDs) != 1 {
					t.Fatalf("failed join changed room membership: %v", stored.UserIDs)
				}
				return
			}
			if err != nil {
				t.Fatalf("AddUserToRoom() error = %v", err)
			}

			stored := loadRoom(t, client, tt.room.RoomID)
			if !reflect.DeepEqual(stored.UserIDs, []string{"host", "guest"}) {
				t.Fatalf("room users = %v", stored.UserIDs)
			}
			status := loadUserStatus(t, client, "guest")
			if status.Status != entity.UserStatusInRoom || status.RoomID != tt.room.RoomID {
				t.Fatalf("guest status = %+v", status)
			}
		})
	}
}

func TestSetUserPreparationAddRemoveAndIdempotentCases(t *testing.T) {
	client := newTestRedis(t)
	room := entity.Room{
		RoomID: "prepare", UserIDs: []string{"host", "guest"},
		HosterID: "host", Prepared: []string{"host"},
		Status: entity.RoomStatusWaiting,
	}
	storeJSON(t, client, "room:"+room.RoomID, room)
	storeJSON(t, client, "user_status:guest", entity.UserStatus{
		UserID: "guest", Status: entity.UserStatusInRoom, RoomID: room.RoomID,
	})

	if err := service.SetUserPreparation(client, room.RoomID, "guest", true); err != nil {
		t.Fatalf("prepare user: %v", err)
	}
	if err := service.SetUserPreparation(client, room.RoomID, "guest", true); err != nil {
		t.Fatalf("repeat prepare user: %v", err)
	}
	if got := loadRoom(t, client, room.RoomID).Prepared; !reflect.DeepEqual(got, []string{"host", "guest"}) {
		t.Fatalf("prepared users after repeated prepare = %v", got)
	}

	if err := service.SetUserPreparation(client, room.RoomID, "guest", false); err != nil {
		t.Fatalf("unprepare user: %v", err)
	}
	if err := service.SetUserPreparation(client, room.RoomID, "guest", false); err != nil {
		t.Fatalf("repeat unprepare user: %v", err)
	}
	if got := loadRoom(t, client, room.RoomID).Prepared; !reflect.DeepEqual(got, []string{"host"}) {
		t.Fatalf("prepared users after unprepare = %v", got)
	}
}

func TestSetUserPreparationRejectsOutOfRoomAndStartedGame(t *testing.T) {
	tests := []struct {
		name   string
		status string
		state  string
		want   string
	}{
		{name: "user in lobby", status: entity.UserStatusInLobby, state: entity.RoomStatusWaiting, want: "user is not in room"},
		{name: "game started", status: entity.UserStatusInRoom, state: entity.RoomStatusInGame, want: "game has already started"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestRedis(t)
			room := entity.Room{
				RoomID: "prepare-error", UserIDs: []string{"guest"},
				Prepared: []string{}, Status: tt.state,
			}
			storeJSON(t, client, "room:"+room.RoomID, room)
			storeJSON(t, client, "user_status:guest", entity.UserStatus{
				UserID: "guest", Status: tt.status, RoomID: room.RoomID,
			})

			err := service.SetUserPreparation(client, room.RoomID, "guest", true)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("SetUserPreparation() error = %v, want containing %q", err, tt.want)
			}
			if got := loadRoom(t, client, room.RoomID).Prepared; len(got) != 0 {
				t.Fatalf("rejected preparation changed room: %v", got)
			}
		})
	}
}

func TestDeleteUserFromRoomUpdatesStatusAndDeletesLastMemberRoom(t *testing.T) {
	tests := []struct {
		name  string
		users []string
	}{
		{name: "room remains", users: []string{"host", "guest"}},
		{name: "room becomes empty", users: []string{"guest"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestRedis(t)
			room := entity.Room{
				RoomID: "leave", UserIDs: tt.users, HosterID: tt.users[0],
				Status: entity.RoomStatusWaiting,
			}
			storeJSON(t, client, "room:"+room.RoomID, room)
			storeJSON(t, client, "user_status:guest", entity.UserStatus{
				UserID: "guest", Status: entity.UserStatusInRoom, RoomID: room.RoomID,
			})

			if err := service.DeleteUserFromRoom(client, room.RoomID, "guest"); err != nil {
				t.Fatalf("DeleteUserFromRoom() error = %v", err)
			}
			status := loadUserStatus(t, client, "guest")
			if status.Status != entity.UserStatusInLobby || status.RoomID != "" {
				t.Fatalf("left user status = %+v", status)
			}
			if len(tt.users) == 1 {
				if _, err := client.Get(context.Background(), "room:"+room.RoomID).Result(); !errors.Is(err, redis.Nil) {
					t.Fatalf("empty room lookup error = %v, want redis.Nil", err)
				}
				return
			}
			stored := loadRoom(t, client, room.RoomID)
			if !reflect.DeepEqual(stored.UserIDs, []string{"host"}) {
				t.Fatalf("remaining users = %v", stored.UserIDs)
			}
		})
	}
}

func TestEndRoomGameNormalizesFinishedRoomAndIgnoresMissingOrWaitingRoom(t *testing.T) {
	client := newTestRedis(t)
	if err := service.EndRoomGame(client, "missing"); err != nil {
		t.Fatalf("EndRoomGame(missing) error = %v", err)
	}

	storeJSON(t, client, "room:waiting", entity.Room{
		RoomID: "waiting", UserIDs: []string{"host"}, HosterID: "host",
		Prepared: []string{"host"}, Status: entity.RoomStatusWaiting,
	})
	if err := service.EndRoomGame(client, "waiting"); err != nil {
		t.Fatalf("EndRoomGame(waiting) error = %v", err)
	}
	if got := loadRoom(t, client, "waiting"); got.Status != entity.RoomStatusWaiting ||
		!reflect.DeepEqual(got.Prepared, []string{"host"}) {
		t.Fatalf("waiting room unexpectedly changed: %+v", got)
	}

	storeJSON(t, client, "room:finished", entity.Room{
		RoomID: "finished", UserIDs: []string{"host", "guest"},
		DisconnectedUserIDs: []string{"guest"}, HosterID: "guest",
		Prepared: []string{"host", "guest"}, Status: entity.RoomStatusFinished,
	})
	storeJSON(t, client, "user_status:host", entity.UserStatus{
		UserID: "host", Status: entity.UserStatusInGame, RoomID: "finished",
	})
	storeJSON(t, client, "user_status:guest", entity.UserStatus{
		UserID: "guest", Status: entity.UserStatusInGame, RoomID: "finished",
		ConnectionStatus: entity.UserConnectionStatusDisconnected,
	})
	if err := service.EndRoomGame(client, "finished"); err != nil {
		t.Fatalf("EndRoomGame(finished) error = %v", err)
	}
	got := loadRoom(t, client, "finished")
	if got.Status != entity.RoomStatusWaiting || got.HosterID != "host" ||
		!reflect.DeepEqual(got.UserIDs, []string{"host"}) || len(got.Prepared) != 0 ||
		len(got.DisconnectedUserIDs) != 0 {
		t.Fatalf("finished room was not reset correctly: %+v", got)
	}
	if status := loadUserStatus(t, client, "host"); status.Status != entity.UserStatusInRoom {
		t.Fatalf("connected user's status = %+v", status)
	}
	if _, err := client.Get(context.Background(), "user_status:guest").Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("disconnected user's status lookup error = %v, want redis.Nil", err)
	}
}

func TestStartRejectsInvalidModeAndRoster(t *testing.T) {
	users := []string{"host", "z", "b", "a"}
	for _, tt := range []struct {
		name, mode        string
		members, prepared []string
	}{
		{"invalid mode", "team", users, users},
		{"small solo", "solo", users[:3], users[:3]},
		{"small duo", "duo", users[:2], users[:2]},
		{"duplicate member", "duo", []string{"host", "z", "z", "a"}, users},
		{"spoofed readiness", "solo", users, []string{"host", "z", "b", "fake"}},
		{"duplicate readiness", "duo", users, []string{"host", "z", "b", "b"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestRedis(t)
			room := entity.Room{RoomID: "r", HosterID: "host", UserIDs: tt.members, Prepared: tt.prepared, Status: entity.RoomStatusWaiting}
			storeJSON(t, client, "room:r", room)
			if err := service.StartRoomGameWithMode(client, "r", "host", "match", tt.mode); err == nil {
				t.Fatal("invalid start accepted")
			}
			if got := loadRoom(t, client, "r"); !reflect.DeepEqual(got, room) {
				t.Fatalf("room changed: %+v", got)
			}
		})
	}
}
