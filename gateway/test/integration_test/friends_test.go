package integrationtest

import (
	"context"
	"gateway/internal/client/userdata"
	"gateway/internal/router"
	pb "gateway/proto/userdata/gen"
	"github.com/alicebob/miniredis/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type friendBackend struct {
	pb.UnimplementedFriendServiceServer
	changes atomic.Int32
}

func (s *friendBackend) ListFriends(_ context.Context, r *pb.FriendListRequest) (*pb.FriendListResponse, error) {
	if r.PlayerId != "123456789012" || r.Limit != 20 {
		return nil, status.Error(codes.InvalidArgument, "unexpected list")
	}
	if r.Kind == "outgoing" {
		return &pb.FriendListResponse{}, nil
	}
	return &pb.FriendListResponse{PlayerIds: []string{"234567890123"}}, nil
}
func (s *friendBackend) ChangeFriend(_ context.Context, r *pb.FriendChangeRequest) (*pb.FriendChangeResponse, error) {
	if r.PlayerId != "123456789012" || r.TargetId != "234567890123" {
		return nil, status.Error(codes.InvalidArgument, "unexpected caller")
	}
	s.changes.Add(1)
	if r.Action == "reject" {
		return nil, status.Error(codes.FailedPrecondition, "missing request")
	}
	return &pb.FriendChangeResponse{Success: true}, nil
}
func TestFriendsAuthenticatedActions(t *testing.T) {
	t.Setenv("HTTP_IDEMPOTENCY_HMAC_KEY", "test-only")
	friends := &friendBackend{}
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterUserDataServiceServer(s, directoryServer{})
		pb.RegisterFriendServiceServer(s, friends)
	})
	users, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer users.Close()
	db := newTestRedisClient(miniredis.RunT(t).Addr())
	defer db.Close()
	jwt := testJWTService(t)
	token, err := jwt.Issue("private-a")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(users, db, nil, time.Second, jwt, nil, nil)
	request := func(action, body, key string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/friends/"+action, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		text := rec.Body.String()
		if rec.Code != want || strings.Contains(text, "private-") {
			t.Fatalf("%s status %d: %s", action, rec.Code, text)
		}
		return text
	}
	const body = `{"targetId":"234567890123"}`
	request("apply", body, "one", 200)
	request("apply", body, "one", 200)
	if friends.changes.Load() != 1 {
		t.Fatal("request replayed")
	}
	request("apply", `{"targetId":"123456789012"}`, "", 400)
	request("apply", `{"targetId":"234567890123","playerId":"345678901234"}`, "", 400)
	request("respond", body, "", 400)
	request("respond", `{"targetId":"234567890123","accept":true}`, "", 200)
	request("respond", `{"targetId":"234567890123","accept":false}`, "", 409)
	request("remove", body, "", 200)
	if v := request("list", "{}", "", 200); !strings.Contains(v, "234567890123") {
		t.Fatal(v)
	}
	if v := request("requests", `{"outgoing":true}`, "", 200); !strings.Contains(v, `"items":[]`) {
		t.Fatal(v)
	}
}
