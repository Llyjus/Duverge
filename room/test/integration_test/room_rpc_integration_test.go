package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"room/internal/entity"
	roomserver "room/internal/server"
	pb "room/proto/gen"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestRoomLifecycleRPCPersistsRoomAndIdempotencyState(t *testing.T) {
	client := resilienceRedis(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	hostID := "rpc-host-" + suffix
	guestID := "rpc-guest-" + suffix
	messageIDs := []string{
		"rpc-create-" + suffix,
		"rpc-join-" + suffix,
		"rpc-prepare-host-" + suffix,
		"rpc-prepare-guest-" + suffix,
		"rpc-start-" + suffix,
		"rpc-end-" + suffix,
	}
	keys := []string{"user_status:" + hostID, "user_status:" + guestID}
	for _, messageID := range messageIDs {
		keys = append(keys, "message_id:"+messageID)
		keys = append(keys, "message_result:"+messageID)
	}
	t.Cleanup(func() { _ = client.Del(context.Background(), keys...).Err() })

	guestStatus, err := json.Marshal(entity.UserStatus{
		UserID: guestID, Status: entity.UserStatusInLobby,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Set(context.Background(), "user_status:"+guestID, guestStatus, 0).Err(); err != nil {
		t.Fatal(err)
	}
	for _, messageID := range messageIDs {
		if err := client.Set(context.Background(), "message_id:"+messageID, "uncompleted", 0).Err(); err != nil {
			t.Fatal(err)
		}
	}

	rpcClient := newRoomRPCClient(t, client)
	createResponse, err := rpcClient.CreateRoom(context.Background(), &pb.CreateRoomRequest{
		UserId: hostID, MessageId: messageIDs[0],
	})
	if err != nil {
		t.Fatalf("CreateRoom RPC error = %v", err)
	}
	roomID := createResponse.GetRoomId()
	if roomID == "" {
		t.Fatal("CreateRoom RPC returned an empty room ID")
	}
	t.Cleanup(func() { _ = client.Del(context.Background(), "room:"+roomID).Err() })
	replayCreate, err := rpcClient.CreateRoom(context.Background(), &pb.CreateRoomRequest{
		UserId: hostID, MessageId: messageIDs[0],
	})
	if err != nil || replayCreate.GetRoomId() != roomID {
		t.Fatalf("replayed CreateRoom = (%q, %v), want original room %q", replayCreate.GetRoomId(), err, roomID)
	}

	joinResponse, err := rpcClient.JoinRoom(context.Background(), &pb.JoinRoomRequest{
		RoomId: roomID, UserId: guestID, MessageId: messageIDs[1],
	})
	if err != nil {
		t.Fatalf("JoinRoom RPC error = %v", err)
	}
	if !joinResponse.GetResult() {
		t.Fatal("JoinRoom RPC result = false, want true")
	}
	roomInfo, err := rpcClient.GetRoomInfo(context.Background(), &pb.GetRoomInfoRequest{RoomId: roomID})
	if err != nil {
		t.Fatalf("GetRoomInfo RPC error = %v", err)
	}
	if len(roomInfo.GetUserIds()) != 2 || roomInfo.GetUserIds()[0] != hostID || roomInfo.GetUserIds()[1] != guestID {
		t.Fatalf("GetRoomInfo users = %v, want [%s %s]", roomInfo.GetUserIds(), hostID, guestID)
	}

	for index, userID := range []string{hostID, guestID} {
		response, err := rpcClient.SetPreparation(context.Background(), &pb.SetPreparationRequest{
			RoomId: roomID, UserId: userID, TargetStatus: true, MessageId: messageIDs[2+index],
		})
		if err != nil {
			t.Fatalf("SetPreparation(%s) RPC error = %v", userID, err)
		}
		if !response.GetStatus() {
			t.Fatalf("SetPreparation(%s) returned false status", userID)
		}
	}

	startResponse, err := rpcClient.StartGame(context.Background(), &pb.StartGameRequest{
		RoomId: roomID, UserId: hostID, MessageId: messageIDs[4],
	})
	if err != nil {
		t.Fatalf("StartGame RPC error = %v", err)
	}
	if !startResponse.GetResult() {
		t.Fatal("StartGame RPC result = false, want true")
	}
	if room := loadIntegrationRoom(t, client, roomID); room.Status != entity.RoomStatusInGame {
		t.Fatalf("room status after StartGame = %q, want in_game", room.Status)
	}

	endResponse, err := rpcClient.EndGame(context.Background(), &pb.EndGameRequest{
		RoomId: roomID, MessageId: messageIDs[5],
	})
	if err != nil {
		t.Fatalf("EndGame RPC error = %v", err)
	}
	if !endResponse.GetResult() {
		t.Fatal("EndGame RPC result = false, want true")
	}
	finalRoom := loadIntegrationRoom(t, client, roomID)
	if finalRoom.Status != entity.RoomStatusWaiting || len(finalRoom.UserIDs) != 2 ||
		len(finalRoom.Prepared) != 0 || len(finalRoom.DisconnectedUserIDs) != 0 {
		t.Fatalf("room after EndGame = %+v", finalRoom)
	}
	for _, userID := range []string{hostID, guestID} {
		if userStatus := loadIntegrationUserStatus(t, client, userID); userStatus.Status != entity.UserStatusInRoom {
			t.Fatalf("user %s status after EndGame = %+v", userID, userStatus)
		}
	}
	for _, messageID := range messageIDs {
		state, err := client.Get(context.Background(), "message_id:"+messageID).Result()
		if err != nil || state != "completed" {
			t.Fatalf("message %s state = %q, %v; want completed", messageID, state, err)
		}
	}
}

func TestLeaveRoomRPCUpdatesStatusAndRemovesLastMemberRoom(t *testing.T) {
	tests := []struct {
		name        string
		userIDs     []string
		wantRoom    bool
		wantMembers []string
	}{
		{
			name:        "room remains for other member",
			userIDs:     []string{"leave-host"},
			wantRoom:    true,
			wantMembers: []string{"leave-host"},
		},
		{
			name:     "last member removes room",
			userIDs:  nil,
			wantRoom: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := resilienceRedis(t)
			suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
			roomID := "leave-rpc-" + suffix
			userID := "leave-user-" + suffix
			messageID := "leave-message-" + suffix
			roomKey := "room:" + roomID
			statusKey := "user_status:" + userID
			messageKey := "message_id:" + messageID
			resultKey := "message_result:" + messageID
			keys := []string{roomKey, statusKey, messageKey, resultKey}
			for _, otherID := range tt.userIDs {
				keys = append(keys, "user_status:"+otherID)
			}
			t.Cleanup(func() { _ = client.Del(context.Background(), keys...).Err() })

			hosterID := userID
			if len(tt.userIDs) > 0 {
				hosterID = tt.userIDs[0]
			}
			roomData, err := json.Marshal(entity.Room{
				RoomID: roomID, MaximumSize: 4,
				UserIDs:  append(append([]string{}, tt.userIDs...), userID),
				HosterID: hosterID, Status: entity.RoomStatusWaiting,
			})
			if err != nil {
				t.Fatal(err)
			}
			userStatusData, err := json.Marshal(entity.UserStatus{
				UserID: userID, Status: entity.UserStatusInRoom, RoomID: roomID,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := client.Set(context.Background(), roomKey, roomData, 0).Err(); err != nil {
				t.Fatal(err)
			}
			if err := client.Set(context.Background(), statusKey, userStatusData, 0).Err(); err != nil {
				t.Fatal(err)
			}
			for _, otherID := range tt.userIDs {
				otherStatusData, err := json.Marshal(entity.UserStatus{
					UserID: otherID, Status: entity.UserStatusInRoom, RoomID: roomID,
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := client.Set(context.Background(), "user_status:"+otherID, otherStatusData, 0).Err(); err != nil {
					t.Fatal(err)
				}
			}
			if err := client.Set(context.Background(), messageKey, "uncompleted", 0).Err(); err != nil {
				t.Fatal(err)
			}

			rpcClient := newRoomRPCClient(t, client)
			response, err := rpcClient.LeaveRoom(context.Background(), &pb.LeaveRoomRequest{
				RoomId: roomID, UserId: userID, MessageId: messageID,
			})
			if err != nil {
				t.Fatalf("LeaveRoom RPC error = %v", err)
			}
			if !response.GetResult() {
				t.Fatal("LeaveRoom RPC result = false, want true")
			}
			messageState, err := client.Get(context.Background(), messageKey).Result()
			if err != nil || messageState != "completed" {
				t.Fatalf("message state = %q, %v; want completed", messageState, err)
			}
			replay, err := rpcClient.LeaveRoom(context.Background(), &pb.LeaveRoomRequest{
				RoomId: roomID, UserId: userID, MessageId: messageID,
			})
			if err != nil || !replay.GetResult() {
				t.Fatalf("replayed LeaveRoom = (%v, %v), want original true result", replay, err)
			}

			userStatus, err := client.Get(context.Background(), statusKey).Result()
			if err != nil {
				t.Fatalf("left user status read error = %v", err)
			}
			var updatedStatus entity.UserStatus
			if err := json.Unmarshal([]byte(userStatus), &updatedStatus); err != nil {
				t.Fatal(err)
			}
			if updatedStatus.Status != entity.UserStatusInLobby || updatedStatus.RoomID != "" ||
				updatedStatus.ConnectionStatus != "" {
				t.Fatalf("left user status = %+v, want clean lobby status", updatedStatus)
			}

			storedRoom, err := client.Get(context.Background(), roomKey).Result()
			if !tt.wantRoom {
				if !errors.Is(err, redis.Nil) {
					t.Fatalf("last-member room read error = %v, want redis.Nil", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("remaining room read error = %v", err)
			}
			var updatedRoom entity.Room
			if err := json.Unmarshal([]byte(storedRoom), &updatedRoom); err != nil {
				t.Fatal(err)
			}
			if len(updatedRoom.UserIDs) != len(tt.wantMembers) {
				t.Fatalf("room members = %v, want %v", updatedRoom.UserIDs, tt.wantMembers)
			}
			for i, memberID := range tt.wantMembers {
				if updatedRoom.UserIDs[i] != memberID {
					t.Fatalf("room members = %v, want %v", updatedRoom.UserIDs, tt.wantMembers)
				}
			}
		})
	}
}

func TestLeaveRoomRPCKeepsMessageRetryableWhenOperationFails(t *testing.T) {
	client := resilienceRedis(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	roomID := "leave-failure-room-" + suffix
	userID := "leave-failure-user-" + suffix
	messageID := "leave-failure-message-" + suffix
	roomKey := "room:" + roomID
	statusKey := "user_status:" + userID
	messageKey := "message_id:" + messageID
	t.Cleanup(func() { _ = client.Del(context.Background(), roomKey, statusKey, messageKey).Err() })

	roomData, err := json.Marshal(entity.Room{
		RoomID: roomID, MaximumSize: 4, UserIDs: []string{userID},
		HosterID: userID, Status: entity.RoomStatusWaiting,
	})
	if err != nil {
		t.Fatal(err)
	}
	userStatusData, err := json.Marshal(entity.UserStatus{
		UserID: userID, Status: entity.UserStatusInLobby,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Set(context.Background(), roomKey, roomData, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.Set(context.Background(), statusKey, userStatusData, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.Set(context.Background(), messageKey, "uncompleted", 0).Err(); err != nil {
		t.Fatal(err)
	}

	rpcClient := newRoomRPCClient(t, client)
	if _, err := rpcClient.LeaveRoom(context.Background(), &pb.LeaveRoomRequest{
		RoomId: roomID, UserId: userID, MessageId: messageID,
	}); status.Code(err) != codes.Unknown {
		t.Fatalf("LeaveRoom invalid-state code = %s, error=%v; want Unknown", status.Code(err), err)
	}
	messageState, err := client.Get(context.Background(), messageKey).Result()
	if err != nil || messageState != "uncompleted" {
		t.Fatalf("failed operation message state = %q, %v; want uncompleted for retry", messageState, err)
	}
	storedRoom, err := client.Get(context.Background(), roomKey).Result()
	if err != nil || storedRoom != string(roomData) {
		t.Fatalf("failed leave changed room: state=%q error=%v", storedRoom, err)
	}
	storedStatus, err := client.Get(context.Background(), statusKey).Result()
	if err != nil || storedStatus != string(userStatusData) {
		t.Fatalf("failed leave changed user status: state=%q error=%v", storedStatus, err)
	}
}

func TestUserDisconnectedRPCLocatesRoomWhenStatusRoomIDIsMissing(t *testing.T) {
	client := resilienceRedis(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	roomID := "scan-disconnect-room-" + suffix
	userID := "scan-disconnect-user-" + suffix
	hostID := "scan-disconnect-host-" + suffix
	messageID := "disconnect-message-" + suffix
	roomKey := "room:" + roomID
	statusKey := "user_status:" + userID
	hostStatusKey := "user_status:" + hostID
	messageKey := "message_id:" + messageID
	t.Cleanup(func() {
		_ = client.Del(context.Background(), roomKey, statusKey, hostStatusKey, messageKey).Err()
	})
	sessionID := setActiveSession(t, client, userID)

	roomData, err := json.Marshal(entity.Room{
		RoomID: roomID, MaximumSize: 4, UserIDs: []string{hostID, userID},
		HosterID: hostID, Status: entity.RoomStatusWaiting,
	})
	if err != nil {
		t.Fatal(err)
	}
	userStatusData, err := json.Marshal(entity.UserStatus{
		UserID: userID, Status: entity.UserStatusInRoom,
	})
	if err != nil {
		t.Fatal(err)
	}
	hostStatusData, err := json.Marshal(entity.UserStatus{
		UserID: hostID, Status: entity.UserStatusInRoom, RoomID: roomID,
	})
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string][]byte{
		roomKey: roomData, statusKey: userStatusData, hostStatusKey: hostStatusData,
	} {
		if err := client.Set(context.Background(), key, value, 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.Set(context.Background(), messageKey, "uncompleted", 0).Err(); err != nil {
		t.Fatal(err)
	}

	rpcClient := newRoomRPCClient(t, client)
	response, err := rpcClient.UserDisconnected(context.Background(), &pb.UserDisconnectedRequest{
		UserId: userID, SessionId: sessionID, MessageId: messageID,
	})
	if err != nil {
		t.Fatalf("UserDisconnected RPC error = %v", err)
	}
	if !response.GetResult() {
		t.Fatal("UserDisconnected RPC result = false, want true")
	}
	if _, err := client.Get(context.Background(), statusKey).Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("disconnected user status read error = %v, want redis.Nil", err)
	}
	room := loadIntegrationRoom(t, client, roomID)
	if len(room.UserIDs) != 1 || room.UserIDs[0] != hostID {
		t.Fatalf("room after disconnect = %+v, want only host %q", room, hostID)
	}
	messageState, err := client.Get(context.Background(), messageKey).Result()
	if err != nil || messageState != "completed" {
		t.Fatalf("disconnect message state = %q, %v; want completed", messageState, err)
	}
}

func newRoomRPCClient(t *testing.T, client *redis.Client) pb.RoomServiceClient {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	pb.RegisterRoomServiceServer(server, roomserver.NewRoomServer(client))
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Errorf("serve Room gRPC test server: %v", err)
		}
	}()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
	})

	connection, err := grpc.NewClient(
		"passthrough:///room-test",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return listener.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("create Room gRPC client: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return pb.NewRoomServiceClient(connection)
}
