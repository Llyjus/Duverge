package integrationtest

import (
	"context"
	roomclient "gateway/internal/client/room"
	"gateway/internal/middleware"
	"gateway/internal/service/auth"
	handler "gateway/internal/service/html/room/room"
	pb "gateway/proto/room/gen"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type teamPeer struct {
	pb.UnimplementedRoomServiceServer
}

func (teamPeer) LobbyAction(_ context.Context, r *pb.LobbyActionRequest) (*pb.LobbyActionResponse, error) {
	if r.UserId != "alice" || r.RoomId != "r" || r.MessageId != "request" {
		return nil, status.Error(codes.InvalidArgument, "bad identity")
	}
	if r.Action == "requestSwap" && r.TargetId == "bob" {
		return nil, status.Error(codes.FailedPrecondition, "pending")
	}
	return &pb.LobbyActionResponse{Result: r.Action == "chooseTeam" && r.TeamId == 2 || r.Action == "inviteTeammate" && r.TargetId == "bob"}, nil
}

func TestLobbyHTTPToGRPC(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) { pb.RegisterRoomServiceServer(s, teamPeer{}) })
	client, err := roomclient.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	tokens, err := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "gw", Audience: "test", TTL: time.Minute, Algorithm: "HS256"})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := tokens.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	h := middleware.JWT(tokens, handler.NewHandler(client, startIDs{}))
	for body, want := range map[string]int{
		`{"type":"chooseTeam","roomId":"r","team_id":2}`:           200,
		`{"type":"inviteTeammate","roomId":"r","target_id":"bob"}`: 200,
		`{"type":"requestSwap","roomId":"r","target_id":"bob"}`:    409,
	} {
		req := httptest.NewRequest("POST", "/room/room", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok.Value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s returned %d %s", body, w.Code, w.Body)
		}
	}
}
