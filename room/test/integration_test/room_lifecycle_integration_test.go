package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"room/internal/entity"
	"room/internal/service"

	"github.com/redis/go-redis/v9"
)

func TestRoomLifecyclePersistsStateAcrossJoinStartDisconnectAndEnd(t *testing.T) {
	client := resilienceRedis(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	hostID := "lifecycle-host-" + suffix
	guestID := "lifecycle-guest-" + suffix

	roomID, err := service.CreateRoom(client, hostID)
	if err != nil {
		t.Fatalf("CreateRoom() error = %v", err)
	}
	roomKey := "room:" + roomID
	hostStatusKey := "user_status:" + hostID
	guestStatusKey := "user_status:" + guestID
	t.Cleanup(func() {
		_ = client.Del(context.Background(), roomKey, hostStatusKey, guestStatusKey).Err()
	})
	sessionID := setActiveSession(t, client, guestID)

	statusData, err := json.Marshal(entity.UserStatus{
		UserID: guestID, Status: entity.UserStatusInLobby,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Set(context.Background(), guestStatusKey, statusData, 0).Err(); err != nil {
		t.Fatal(err)
	}

	if err := service.AddUserToRoom(client, roomID, guestID); err != nil {
		t.Fatalf("AddUserToRoom() error = %v", err)
	}
	for _, userID := range []string{hostID, guestID} {
		if err := service.SetUserPreparation(client, roomID, userID, true); err != nil {
			t.Fatalf("SetUserPreparation(%s) error = %v", userID, err)
		}
	}
	if err := service.StartRoomGame(client, roomID, hostID); err != nil {
		t.Fatalf("StartRoomGame() error = %v", err)
	}

	if err := service.HandleDisconnect(context.Background(), client, guestID, sessionID); err != nil {
		t.Fatalf("HandleDisconnect() error = %v", err)
	}
	gameRoom := loadIntegrationRoom(t, client, roomID)
	if gameRoom.Status != entity.RoomStatusInGame ||
		!contains(gameRoom.UserIDs, guestID) ||
		!contains(gameRoom.DisconnectedUserIDs, guestID) {
		t.Fatalf("room after player disconnect = %+v", gameRoom)
	}
	disconnectedStatus := loadIntegrationUserStatus(t, client, guestID)
	if disconnectedStatus.Status != entity.UserStatusInGame ||
		disconnectedStatus.ConnectionStatus != entity.UserConnectionStatusDisconnected {
		t.Fatalf("disconnected player status = %+v", disconnectedStatus)
	}

	if err := service.EndRoomGame(client, roomID); err != nil {
		t.Fatalf("EndRoomGame() error = %v", err)
	}
	finalRoom := loadIntegrationRoom(t, client, roomID)
	if finalRoom.Status != entity.RoomStatusWaiting ||
		finalRoom.HosterID != hostID ||
		len(finalRoom.UserIDs) != 1 || finalRoom.UserIDs[0] != hostID ||
		len(finalRoom.Prepared) != 0 || len(finalRoom.DisconnectedUserIDs) != 0 {
		t.Fatalf("room after game end = %+v", finalRoom)
	}
	if finalStatus := loadIntegrationUserStatus(t, client, hostID); finalStatus.Status != entity.UserStatusInRoom {
		t.Fatalf("host status after game end = %+v", finalStatus)
	}
	if _, err := client.Get(context.Background(), guestStatusKey).Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("disconnected guest status after game end error = %v, want redis.Nil", err)
	}
}

func TestRoomLifecycleRejectsFullRoomAndInvalidTransitions(t *testing.T) {
	client := resilienceRedis(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	hostID := "boundary-host-" + suffix
	roomID, err := service.CreateRoom(client, hostID)
	if err != nil {
		t.Fatalf("CreateRoom() error = %v", err)
	}
	roomKey := "room:" + roomID
	userIDs := []string{
		hostID,
		"boundary-guest-a-" + suffix,
		"boundary-guest-b-" + suffix,
		"boundary-guest-c-" + suffix,
		"boundary-overflow-" + suffix,
	}
	keys := []string{roomKey}
	for _, userID := range userIDs {
		keys = append(keys, "user_status:"+userID)
	}
	t.Cleanup(func() { _ = client.Del(context.Background(), keys...).Err() })

	for _, userID := range userIDs[1:] {
		statusData, err := json.Marshal(entity.UserStatus{
			UserID: userID, Status: entity.UserStatusInLobby,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Set(context.Background(), "user_status:"+userID, statusData, 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
	for _, userID := range userIDs[1:4] {
		if err := service.AddUserToRoom(client, roomID, userID); err != nil {
			t.Fatalf("AddUserToRoom(%s) before capacity reached: %v", userID, err)
		}
	}

	if err := service.AddUserToRoom(client, roomID, userIDs[4]); err == nil ||
		!strings.Contains(err.Error(), "room is full") {
		t.Fatalf("AddUserToRoom() at capacity error = %v, want room is full", err)
	}
	fullRoom := loadIntegrationRoom(t, client, roomID)
	if len(fullRoom.UserIDs) != 4 || contains(fullRoom.UserIDs, userIDs[4]) {
		t.Fatalf("room membership changed after rejected full-room join: %v", fullRoom.UserIDs)
	}
	if status := loadIntegrationUserStatus(t, client, userIDs[4]); status.Status != entity.UserStatusInLobby || status.RoomID != "" {
		t.Fatalf("rejected guest status = %+v, want unchanged lobby state", status)
	}

	if err := service.StartRoomGame(client, roomID, userIDs[1]); err == nil ||
		!strings.Contains(err.Error(), "only the hoster") {
		t.Fatalf("StartRoomGame(non-host) error = %v, want host-only error", err)
	}
	if room := loadIntegrationRoom(t, client, roomID); room.Status != entity.RoomStatusWaiting {
		t.Fatalf("rejected game start changed room state: %q", room.Status)
	}

	if err := service.StartRoomGame(client, "missing-"+suffix, hostID); !errors.Is(err, redis.Nil) {
		t.Fatalf("StartRoomGame(missing room) error = %v, want redis.Nil", err)
	}
}

func loadIntegrationRoom(t *testing.T, client *redis.Client, roomID string) entity.Room {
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

func loadIntegrationUserStatus(t *testing.T, client *redis.Client, userID string) entity.UserStatus {
	t.Helper()
	data, err := client.Get(context.Background(), "user_status:"+userID).Bytes()
	if err != nil {
		t.Fatalf("load user status %s: %v", userID, err)
	}
	var userStatus entity.UserStatus
	if err := json.Unmarshal(data, &userStatus); err != nil {
		t.Fatalf("decode user status %s: %v", userID, err)
	}
	return userStatus
}
