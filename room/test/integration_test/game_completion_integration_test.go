package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"room/internal/entity"
	pb "room/proto/gen"
)

func TestGameCompletionRPCUpdatesOnlyMatchingRoomInstance(t *testing.T) {
	client := resilienceRedis(t)
	suffix := fmt.Sprint(time.Now().UnixNano())
	roomID := "complete-" + suffix
	users := []string{"host-" + suffix, "guest-" + suffix}
	room := entity.Room{
		RoomID: roomID, MaximumSize: 4, UserIDs: users, HosterID: users[0],
		Prepared: append([]string(nil), users...), Status: entity.RoomStatusWaiting,
	}
	storeRoomForCompletionTest(t, client, room)
	for _, userID := range users {
		status := entity.UserStatus{UserID: userID, Status: entity.UserStatusInGame, RoomID: roomID}
		encoded, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Set(context.Background(), "user_status:"+userID, encoded, 0).Err(); err != nil {
			t.Fatal(err)
		}
	}

	startID := "start-" + suffix
	reserveCompletionTestMessages(t, client, startID)
	rpcClient := newRoomRPCClient(t, client)
	started, err := rpcClient.StartGame(context.Background(), &pb.StartGameRequest{RoomId: roomID, UserId: users[0], MessageId: startID})
	if err != nil || !started.GetResult() || started.GetGameInstanceId() == "" {
		t.Fatalf("StartGame()=(%+v,%v), expected an associated instance ID", started, err)
	}
	startedReplay, err := rpcClient.StartGame(context.Background(), &pb.StartGameRequest{RoomId: roomID, UserId: users[0], MessageId: startID})
	if err != nil || startedReplay.GetGameInstanceId() != started.GetGameInstanceId() {
		t.Fatalf("StartGame replay=(%+v,%v), want stable instance ID %q", startedReplay, err, started.GetGameInstanceId())
	}
	if got := loadIntegrationRoom(t, client, roomID); got.GameInstanceID != started.GetGameInstanceId() || got.Status != entity.RoomStatusInGame {
		t.Fatalf("room after start=%+v, instance=%q", got, started.GetGameInstanceId())
	}

	completionID := "game-completion:" + started.GetGameInstanceId()
	completionRequest := &pb.EndGameRequest{
		RoomId: roomID, MessageId: completionID, GameInstanceId: started.GetGameInstanceId(), CompletedAtUnixMillis: time.Now().UnixMilli(),
	}
	completed, err := rpcClient.EndGame(context.Background(), completionRequest)
	if err != nil || !completed.GetResult() {
		t.Fatalf("EndGame completion=(%+v,%v)", completed, err)
	}
	room = loadIntegrationRoom(t, client, roomID)
	if room.Status != entity.RoomStatusWaiting || room.GameInstanceID != "" || len(room.Prepared) != 0 || len(room.UserIDs) != 2 {
		t.Fatalf("room completion state=%+v", room)
	}
	for _, userID := range users {
		userStatus := loadIntegrationUserStatus(t, client, userID)
		if userStatus.Status != entity.UserStatusInRoom {
			t.Fatalf("user status after completion=%+v", userStatus)
		}
	}
	duplicate, err := rpcClient.EndGame(context.Background(), completionRequest)
	if err != nil || !duplicate.GetResult() {
		t.Fatalf("duplicate completion=(%+v,%v)", duplicate, err)
	}

	// Re-associate this room with another instance; delayed completion from the
	// prior owner must be acknowledged as stale and leave the new game untouched.
	room.Prepared = append([]string(nil), users...)
	storeRoomForCompletionTest(t, client, room)
	secondStartID := "start-again-" + suffix
	reserveCompletionTestMessages(t, client, secondStartID)
	second, err := rpcClient.StartGame(context.Background(), &pb.StartGameRequest{RoomId: roomID, UserId: users[0], MessageId: secondStartID})
	if err != nil || !second.GetResult() || second.GetGameInstanceId() == started.GetGameInstanceId() {
		t.Fatalf("second StartGame=(%+v,%v), want a fresh instance ID", second, err)
	}
	stale, err := rpcClient.EndGame(context.Background(), &pb.EndGameRequest{
		RoomId: roomID, MessageId: "late-completion:" + started.GetGameInstanceId(), GameInstanceId: started.GetGameInstanceId(),
	})
	if err != nil || stale.GetResult() {
		t.Fatalf("stale completion=(%+v,%v), want result false", stale, err)
	}
	room = loadIntegrationRoom(t, client, roomID)
	if room.Status != entity.RoomStatusInGame || room.GameInstanceID != second.GetGameInstanceId() {
		t.Fatalf("stale completion altered current room: %+v", room)
	}

	missing, err := rpcClient.EndGame(context.Background(), &pb.EndGameRequest{
		RoomId: "deleted-room", MessageId: "missing-completion:" + suffix, GameInstanceId: "old-instance",
	})
	if err != nil || missing.GetResult() {
		t.Fatalf("completion for missing room=(%+v,%v), want result false", missing, err)
	}
}

func storeRoomForCompletionTest(t *testing.T, client *redis.Client, room entity.Room) {
	t.Helper()
	encoded, err := json.Marshal(room)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Set(context.Background(), "room:"+room.RoomID, encoded, 0).Err(); err != nil {
		t.Fatal(err)
	}
}

func reserveCompletionTestMessages(t *testing.T, client *redis.Client, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := client.Set(context.Background(), "message_id:"+id, "uncompleted", time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGameCompletionRPCPropagatesRedisFailure(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 20 * time.Millisecond, ReadTimeout: 20 * time.Millisecond})
	t.Cleanup(func() { _ = client.Close() })
	rpcClient := newRoomRPCClient(t, client)
	_, err := rpcClient.EndGame(context.Background(), &pb.EndGameRequest{
		RoomId: "room", MessageId: "completion", GameInstanceId: "instance",
	})
	if err == nil {
		t.Fatal("EndGame completion hid a Redis outage")
	}
}

func TestStartFreezesJoinOrderAndMode(t *testing.T) {
	for _, mode := range []string{"", "solo", "duo"} {
		t.Run("mode="+mode, func(t *testing.T) {
			client := resilienceRedis(t)
			id := fmt.Sprint(time.Now().UnixNano())
			users := []string{"host" + id, "z" + id, "b" + id, "a" + id}
			room := entity.Room{RoomID: id, HosterID: users[0], UserIDs: users, Prepared: []string{users[3], users[1], users[0], users[2]}, Status: entity.RoomStatusWaiting}
			storeRoomForCompletionTest(t, client, room)
			reserveCompletionTestMessages(t, client, id)
			rpc := newRoomRPCClient(t, client)
			req := &pb.StartGameRequest{RoomId: id, UserId: users[0], MessageId: id, GameMode: mode}
			first, err := rpc.StartGame(context.Background(), req)
			want := mode
			if want == "" {
				want = "solo"
			}
			if err != nil || first.GetGameMode() != want || !slices.Equal(first.GetUserIds(), users) {
				t.Fatalf("start: %v %v", first, err)
			}
			room.UserIDs = []string{users[0], "replacement"}
			storeRoomForCompletionTest(t, client, room)
			again, err := rpc.StartGame(context.Background(), req)
			if err != nil || first.GameInstanceId != again.GetGameInstanceId() || again.GetGameMode() != want || !slices.Equal(again.GetUserIds(), users) {
				t.Fatalf("replay: %v %v", again, err)
			}
			req.GameMode = "duo"
			if mode == "duo" {
				req.GameMode = "solo"
			}
			if _, err := rpc.StartGame(context.Background(), req); err == nil {
				t.Fatal("changed mode accepted on replay")
			}
		})
	}
}
