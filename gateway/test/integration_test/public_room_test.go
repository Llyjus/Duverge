package integrationtest

import (
	"context"
	"gateway/internal/client/room"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	handler "gateway/internal/service/html/room/room"
	pb "gateway/proto/room/gen"
	users "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"net/http/httptest"
	"strings"
	"testing"
)

type publicRoomServer struct {
	pb.UnimplementedRoomServiceServer
}

func (publicRoomServer) GetRoomInfo(context.Context, *pb.GetRoomInfoRequest) (*pb.GetRoomInfoResponse, error) {
	return &pb.GetRoomInfoResponse{RoomId: "12345", UserIds: []string{"private-a", "private-b"}, HostId: "private-a", Teams: map[string]int32{"private-a": 1, "private-b": 2}, Prepared: []string{"private-b"}, Invites: []string{"private-c"}, Swaps: map[string]string{"private-b": "private-a"}}, nil
}
func (publicRoomServer) JoinRoom(_ context.Context, r *pb.JoinRoomRequest) (*pb.JoinRoomResponse, error) {
	return &pb.JoinRoomResponse{Result: r.InviterId == "private-b" && r.UserId == "private-a"}, nil
}
func (publicRoomServer) LobbyAction(_ context.Context, r *pb.LobbyActionRequest) (*pb.LobbyActionResponse, error) {
	return &pb.LobbyActionResponse{Result: r.TargetId == "private-c" && r.UserId == "private-a"}, nil
}
func TestRoomPublicIDMode(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterRoomServiceServer(s, publicRoomServer{})
		users.RegisterUserDataServiceServer(s, directoryServer{})
	})
	rooms, e := room.NewClient(addr)
	if e != nil {
		t.Fatal(e)
	}
	defer rooms.Close()
	u, e := userdata.NewClient(addr)
	if e != nil {
		t.Fatal(e)
	}
	defer u.Close()
	jwt := testJWTService(t)
	token, e := jwt.Issue("private-a")
	if e != nil {
		t.Fatal(e)
	}
	h := middleware.JWT(jwt, handler.NewHandler(rooms, startIDs{}).WithPlayerIDs(u))
	for _, body := range []string{`{"type":"getRoomInfo","roomId":"12345"}`, `{"type":"inviteTeammate","roomId":"12345","target_id":"345678901234"}`, `{"type":"joinRoom","roomId":"12345","inviter_id":"234567890123"}`} {
		r := httptest.NewRequest("POST", "/room/room", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		r.Header.Set("X-Duverge-IDs", "player")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		text := rec.Body.String()
		if rec.Code != 200 || strings.Contains(text, "private-") {
			t.Fatalf("status %d: %s", rec.Code, text)
		}
		if strings.Contains(body, "getRoomInfo") && (!strings.Contains(text, "345678901234") || !strings.Contains(text, `"234567890123":"123456789012"`)) {
			t.Fatal(text)
		}
	}
}
