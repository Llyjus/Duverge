package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"room/internal/entity"
	"room/internal/operation"

	"github.com/redis/go-redis/v9"
)

func TestRoomOperationsGetUpdateDeleteAndEmptyBoundaries(t *testing.T) {
	client := newTestRedis(t)

	room, err := operation.GetRoom(client, "missing")
	if err != nil || room != nil {
		t.Fatalf("GetRoom(missing) = %v, %v; want nil, nil", room, err)
	}
	if empty, err := operation.CheckRoomIsEmpty(&entity.Room{}); err != nil || !empty {
		t.Fatalf("CheckRoomIsEmpty(empty) = %v, %v", empty, err)
	}
	if empty, err := operation.CheckRoomIsEmpty(&entity.Room{UserIDs: []string{"user"}}); err != nil || empty {
		t.Fatalf("CheckRoomIsEmpty(non-empty) = %v, %v", empty, err)
	}

	want := &entity.Room{RoomID: "mutable", UserIDs: []string{"user"}}
	if err := operation.UpdateRoom(client, want); err != nil {
		t.Fatalf("UpdateRoom() error = %v", err)
	}
	got, err := operation.GetRoom(client, want.RoomID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("GetRoom(updated) = %+v, %v; want %+v", got, err, want)
	}
	if err := operation.DeleteRoom(client, want.RoomID); err != nil {
		t.Fatalf("DeleteRoom() error = %v", err)
	}
	if room, err := operation.GetRoom(client, want.RoomID); err != nil || room != nil {
		t.Fatalf("GetRoom(deleted) = %v, %v; want nil, nil", room, err)
	}

	if err := client.Set(context.Background(), "room:invalid", "not-json", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.GetRoom(client, "invalid"); err == nil {
		t.Fatal("GetRoom(invalid JSON) returned nil error")
	}
}

func TestUserOperationsReadWriteAndSessionGuards(t *testing.T) {
	client := newTestRedis(t)
	ctx := context.Background()

	if status, err := operation.CheckUserStatus(client, "missing"); err != nil || status != "" {
		t.Fatalf("CheckUserStatus(missing) = %q, %v", status, err)
	}
	if status, err := operation.GetUserStatus(ctx, client, "missing"); err != nil || status != nil {
		t.Fatalf("GetUserStatus(missing) = %v, %v", status, err)
	}
	if current, err := operation.IsCurrentSession(ctx, client, "missing", "session"); err != nil || current {
		t.Fatalf("IsCurrentSession(missing) = %v, %v", current, err)
	}
	if err := operation.UpdateUserStatus(client, "user", entity.UserStatusInLobby); err != nil {
		t.Fatalf("UpdateUserStatus() error = %v", err)
	}
	if status, err := operation.CheckUserStatus(client, "user"); err != nil || status != entity.UserStatusInLobby {
		t.Fatalf("CheckUserStatus(existing) = %q, %v", status, err)
	}
	gotStatus, err := operation.GetUserStatus(ctx, client, "user")
	if err != nil || gotStatus == nil || gotStatus.UserID != "user" || gotStatus.Status != entity.UserStatusInLobby {
		t.Fatalf("GetUserStatus(existing) = %+v, %v", gotStatus, err)
	}
	if err := client.Set(ctx, "user_status:invalid", "not-json", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.CheckUserStatus(client, "invalid"); err == nil {
		t.Fatal("CheckUserStatus(invalid JSON) returned nil error")
	}
	if _, err := operation.GetUserStatus(ctx, client, "invalid"); err == nil {
		t.Fatal("GetUserStatus(invalid JSON) returned nil error")
	}

	if err := client.Set(ctx, "session_account:user", "session:current", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if current, err := operation.IsCurrentSession(ctx, client, "user", "current"); err != nil || !current {
		t.Fatalf("IsCurrentSession(current) = %v, %v", current, err)
	}
	if current, err := operation.IsCurrentSession(ctx, client, "user", "stale"); err != nil || current {
		t.Fatalf("IsCurrentSession(stale) = %v, %v", current, err)
	}
	if err := operation.DeleteUserStatusIfCurrentSession(ctx, client, "user", "stale"); !errors.Is(err, operation.ErrStaleSession) {
		t.Fatalf("DeleteUserStatusIfCurrentSession(stale) error = %v", err)
	}
	if err := operation.DeleteUserStatusIfCurrentSession(ctx, client, "user", "current"); err != nil {
		t.Fatalf("DeleteUserStatusIfCurrentSession(current) error = %v", err)
	}
	if _, err := client.Get(ctx, "user_status:user").Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("deleted status lookup error = %v, want redis.Nil", err)
	}
}

func TestHostAndMembershipOperationsHandleMissingMembers(t *testing.T) {
	room := &entity.Room{HosterID: "host", UserIDs: []string{"a", "b"}}
	if host, err := operation.CheckHoster(room, "host"); err != nil || !host {
		t.Fatalf("CheckHoster(host) = %v, %v", host, err)
	}
	if host, err := operation.CheckHoster(room, "guest"); err != nil || host {
		t.Fatalf("CheckHoster(guest) = %v, %v", host, err)
	}
	if updated, err := operation.RandomHoster(room); err != nil || !containsString(room.UserIDs, updated.HosterID) {
		t.Fatalf("RandomHoster() = %+v, %v", updated, err)
	}
	emptyRoom := &entity.Room{}
	if updated, err := operation.RandomHoster(emptyRoom); err != nil || updated.HosterID != "" {
		t.Fatalf("RandomHoster(empty) = %+v, %v", updated, err)
	}

	if err := operation.DeleteUser(room, "a"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(room.UserIDs, []string{"b"}) {
		t.Fatalf("members after deleting first = %v", room.UserIDs)
	}
	if err := operation.DeleteUser(room, "not-present"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(room.UserIDs, []string{"b"}) {
		t.Fatalf("deleting absent member changed users = %v", room.UserIDs)
	}
}

func TestStartAndEndGameOperationsNormalizeAndErrorOnMalformedData(t *testing.T) {
	client := newTestRedis(t)
	ctx := context.Background()
	if err := client.Set(ctx, "room:broken-start", "invalid", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := operation.StartGame(client, "missing", "host"); !errors.Is(err, redis.Nil) {
		t.Fatalf("StartGame(missing) error = %v, want redis.Nil", err)
	}
	if err := operation.StartGame(client, "broken-start", "host"); err == nil {
		t.Fatal("StartGame(malformed room) returned nil error")
	}
	if err := operation.EndGame(client, "broken-start"); err == nil {
		t.Fatal("EndGame(malformed room) returned nil error")
	}

	room := entity.Room{
		RoomID: "game-ops", UserIDs: []string{"host", "guest", "lost"},
		DisconnectedUserIDs: []string{"lost"}, HosterID: "host",
		Prepared: []string{"host", "guest"}, Status: entity.RoomStatusWaiting,
	}
	storeJSON(t, client, "room:"+room.RoomID, room)
	if err := operation.StartGame(client, room.RoomID, "host"); err == nil {
		t.Fatal("StartGame accepted an unprepared room")
	}
	room.Prepared = []string{"host", "guest", "lost"}
	storeJSON(t, client, "room:"+room.RoomID, room)
	if err := operation.StartGame(client, room.RoomID, "host"); err != nil {
		t.Fatalf("StartGame() error = %v", err)
	}
	started := loadRoom(t, client, room.RoomID)
	if started.Status != entity.RoomStatusInGame {
		t.Fatalf("started status = %q", started.Status)
	}
	lostStatus := loadUserStatus(t, client, "lost")
	if lostStatus.Status != entity.UserStatusInGame ||
		lostStatus.ConnectionStatus != entity.UserConnectionStatusDisconnected {
		t.Fatalf("disconnected member status = %+v", lostStatus)
	}

	if err := operation.EndGame(client, room.RoomID); err != nil {
		t.Fatalf("EndGame() error = %v", err)
	}
	ended := loadRoom(t, client, room.RoomID)
	if ended.Status != entity.RoomStatusWaiting ||
		!reflect.DeepEqual(ended.UserIDs, []string{"host", "guest"}) ||
		ended.HosterID != "host" || len(ended.Prepared) != 0 {
		t.Fatalf("ended room = %+v", ended)
	}
	if _, err := client.Get(ctx, "user_status:lost").Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("disconnected user status error = %v, want redis.Nil", err)
	}
	if status := loadUserStatus(t, client, "guest"); status.Status != entity.UserStatusInRoom {
		t.Fatalf("connected user status = %+v", status)
	}

	if err := client.Set(ctx, "room:bad-json", "{", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := operation.StartGame(client, "bad-json", "host"); err == nil {
		t.Fatal("StartGame(bad JSON) returned nil error")
	}
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
