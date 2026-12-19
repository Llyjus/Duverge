package unittest

import (
	"context"
	"encoding/json"
	"gateway/internal/middleware"
	roomhandler "gateway/internal/service/html/room/room"
	"gateway/internal/service/html/room/user"
	pb "gateway/proto/room/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type lobbyFake struct {
	roomServiceFake
	create *pb.CreateRoomRequest
	join   *pb.JoinRoomRequest
	action *pb.LobbyActionRequest
	calls  int
	err    error
}

func (f *lobbyFake) CreateRoom(_ context.Context, r *pb.CreateRoomRequest) (*pb.CreateRoomResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	f.create = r
	return &pb.CreateRoomResponse{RoomId: "r"}, nil
}
func (f *lobbyFake) JoinRoom(_ context.Context, r *pb.JoinRoomRequest) (*pb.JoinRoomResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	f.join = r
	return &pb.JoinRoomResponse{Result: true}, nil
}
func (f *lobbyFake) LobbyAction(_ context.Context, r *pb.LobbyActionRequest) (*pb.LobbyActionResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	f.action = r
	return &pb.LobbyActionResponse{Result: true}, nil
}
func (f *lobbyFake) GetRoomInfo(context.Context, *pb.GetRoomInfoRequest) (*pb.GetRoomInfoResponse, error) {
	return &pb.GetRoomInfoResponse{RoomId: "r", UserIds: []string{"alice"}, RoomType: "custom", GameMode: "duo", Teams: map[string]int32{"alice": 2}, MaximumSize: 4, HostId: "alice", Status: "waiting", Swaps: map[string]string{"alice": "dave"}, Invites: []string{"bob", "carol"}}, nil
}
func TestLobbyHTTP(t *testing.T) {
	tokens := testTokenService(t)
	token, err := tokens.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	rooms := &lobbyFake{}
	store := &httpStoreFake{}
	mux := http.NewServeMux()
	mux.Handle("/room/user", user.NewHandler(rooms, store))
	mux.Handle("/room/room", roomhandler.NewHandler(rooms, store))
	handler := middleware.JWTWithLegacyBodyToken(tokens, mux)
	send := func(path, key, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s returned %d %s, want %d", body, w.Code, w.Body, want)
		}
		return w.Body.String()
	}
	const create = `{"type":"createRoom","room_type":"custom","game_mode":"duo","team_id":2}`
	const join = `{"type":"joinRoom","roomId":"r","team_id":1}`
	const mode = `{"type":"setMode","roomId":"r","game_mode":"solo","userId":"bob"}`
	for i := 0; i < 2; i++ {
		send("/room/user", "create-key", create, 200)
		send("/room/room", "join-key", join, 200)
		send("/room/room", "mode-key", mode, 200)
	}
	for old, replacement := range map[string]string{"custom": "ranked", "2": "1"} {
		send("/room/user", "create-key", strings.Replace(create, old, replacement, 1), 409)
	}
	send("/room/room", "join-key", strings.Replace(join, "1", "2", 1), 409)
	send("/room/room", "mode-key", strings.Replace(mode, "solo", "duo", 1), 409)
	send("/room/room", "bad-team", strings.Replace(join, "1", "3", 1), 400)
	send("/room/user", "bad-type", strings.Replace(create, "custom", "invalid", 1), 400)
	send("/room/room", "bad-mode", strings.Replace(mode, "solo", "invalid", 1), 400)
	if rooms.calls != 3 || rooms.create.GetRoomType() != "custom" || rooms.create.GetGameMode() != "duo" || rooms.create.GetTeamId() != 2 || rooms.join.GetTeamId() != 1 || rooms.action.GetUserId() != "alice" || rooms.action.GetMessageId() != "idem-message" || rooms.action.GetGameMode() != "solo" || rooms.action.GetAction() != "setMode" {
		t.Fatalf("calls=%d create=%v join=%v action=%v", rooms.calls, rooms.create, rooms.join, rooms.action)
	}
	send("/room/user", "bad-solo", strings.Replace(create, "duo", "solo", 1), 400)
	send("/room/user", "bad-default", `{"type":"createRoom","team_id":1}`, 400)
	const choose = `{"type":"chooseTeam","roomId":"r","team_id":1}`
	send("/room/room", "choose", choose, 200)
	if rooms.action.TeamId != 1 || rooms.action.Action != "chooseTeam" {
		t.Fatal(rooms.action)
	}
	send("/room/room", "choose", strings.Replace(choose, "1", "2", 1), 409)
	send("/room/room", "invalid", strings.Replace(choose, "1", "0", 1), 400)
	for _, op := range []string{"requestSwap", "acceptSwap", "declineSwap", "inviteTeammate", "revokeInvite"} {
		body := `{"type":"` + op + `","roomId":"r","target_id":"bob","userId":"eve"}`
		before := rooms.calls
		send("/room/room", op, body, 200)
		send("/room/room", op, body, 200)
		send("/room/room", op, strings.Replace(body, "bob", "eve", 1), 409)
		send("/room/room", op, strings.Replace(body, "bob", " ", 1), 400)
		if rooms.calls != before+1 || rooms.action.Action != op || rooms.action.TargetId != "bob" || rooms.action.UserId != "alice" {
			t.Fatal(rooms.action)
		}
	}
	for code, want := range map[codes.Code]int{codes.PermissionDenied: 403, codes.FailedPrecondition: 409, codes.InvalidArgument: 400} {
		rooms.err = status.Error(code, "private")
		send("/room/room", "", choose, want)
		send("/room/room", "", join, want)
		send("/room/user", "", create, want)
	}
	rooms.err = nil
	body := send("/room/room", "", `{"type":"getRoomInfo","roomId":"r"}`, 200)
	var info map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &info); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"roomId": `["alice"]`, "teams": `{"alice":2}`, "host_id": `"alice"`, "room_type": `"custom"`, "game_mode": `"duo"`, "maximum_size": "4", "swaps": `{"alice":"dave"}`, "invites": `["bob","carol"]`} {
		if string(info[key]) != want {
			t.Errorf("%s in %s, want %s", key, body, want)
		}
	}

	for viewer, want := range map[string]string{"bob": `["bob"]`, "eve": "null"} {
		token, err = tokens.Issue(viewer)
		if err != nil {
			t.Fatal(err)
		}
		body := send("/room/room", "", `{"type":"getRoomInfo","roomId":"r"}`, 200)
		if json.Unmarshal([]byte(body), &info) != nil || string(info["swaps"]) != "null" || string(info["invites"]) != want {
			t.Fatalf("%s saw %s", viewer, body)
		}
	}
}
