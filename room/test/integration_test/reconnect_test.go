package service

import (
	"context"
	"encoding/json"
	"room/internal/entity"
	pb "room/proto/gen"
	"strconv"
	"testing"
	"time"
)

func TestReconnectFencesDelayedDisconnect(t *testing.T) {
	db := resilienceRedis(t)
	rpc := newRoomRPCClient(t, db)
	ctx := context.Background()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	user, room, match := "u"+suffix, "r"+suffix, "i"+suffix
	statusKey, ownerKey, roomKey := "user_status:"+user, "session_account:"+user, "room:"+room
	keys := []string{statusKey, ownerKey, roomKey}
	t.Cleanup(func() { db.Del(ctx, keys...) })
	claim := func(id string) *pb.UserConnectedResponse {
		t.Helper()
		r, e := rpc.UserConnected(ctx, &pb.UserConnectedRequest{UserId: user, ConnectionId: id})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	disconnect := func(id string) {
		t.Helper()
		message := suffix + id
		keys = append(keys, "message_id:"+message, "message_result:"+message)
		if err := db.Set(ctx, "message_id:"+message, "uncompleted", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		if _, err := rpc.UserDisconnected(ctx, &pb.UserDisconnectedRequest{UserId: user, SessionId: id, MessageId: message}); err != nil {
			t.Fatal(err)
		}
	}
	if claim("first").RoomId != "" {
		t.Fatal("unexpected room")
	}
	seed := func(k string, v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Set(ctx, k, raw, 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
	seed(statusKey, entity.UserStatus{UserID: user, RoomID: room, Status: entity.UserStatusInGame})
	seed(roomKey, entity.Room{RoomID: room, UserIDs: []string{user}, HosterID: user, GameInstanceID: match, Status: entity.RoomStatusInGame})
	disconnect("first")
	if len(loadIntegrationRoom(t, db, room).DisconnectedUserIDs) != 1 {
		t.Fatal("missing offline mark")
	}
	for _, id := range []string{"second", "third"} {
		if r := claim(id); r.RoomId != room || r.GameInstanceId != match {
			t.Fatal(r)
		}
	}
	disconnect("second")
	if r := loadIntegrationRoom(t, db, room); len(r.DisconnectedUserIDs) != 0 || r.GameInstanceID != match {
		t.Fatal(r)
	}
	var status entity.UserStatus
	data, err := db.Get(ctx, statusKey).Bytes()
	if err != nil || json.Unmarshal(data, &status) != nil || status.ConnectionStatus != "" || status.Status != entity.UserStatusInGame {
		t.Fatal(status, err)
	}
	if db.TTL(ctx, statusKey).Val() > 0 {
		t.Fatal("in-game membership expires")
	}
}
