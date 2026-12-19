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

type mailBackend struct {
	pb.UnimplementedMailServiceServer
	changes atomic.Int32
}

func (s *mailBackend) ListMail(_ context.Context, r *pb.MailPage) (*pb.Inbox, error) {
	if r.PlayerId != "123456789012" || r.Limit != 20 {
		return nil, status.Error(codes.InvalidArgument, "bad request")
	}
	res := &pb.Inbox{PlayerId: r.PlayerId}
	if !r.UnreadOnly {
		res.Letters = []*pb.Letter{{MailId: "a", Read: true, Gold: 15, SentAtUnix: 123}}
	}
	return res, nil
}
func (s *mailBackend) ReadMail(_ context.Context, r *pb.MailSelection) (*pb.MailChange, error) {
	if r.PlayerId != "123456789012" || (!r.All && r.MailIds[0] != "a") {
		return nil, status.Error(codes.InvalidArgument, "bad selection")
	}
	s.changes.Add(1)
	return &pb.MailChange{PlayerId: r.PlayerId, Changed: 1}, nil
}
func TestMailAuthenticatedActions(t *testing.T) {
	t.Setenv("HTTP_IDEMPOTENCY_HMAC_KEY", "test-only")
	mail := &mailBackend{}
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterUserDataServiceServer(s, directoryServer{})
		pb.RegisterMailServiceServer(s, mail)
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
		r := httptest.NewRequest(http.MethodPost, "/mail/"+action, strings.NewReader(body))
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
	const body = `{"mailIds":["a"]}`
	for i := 0; i < 2; i++ {
		if got := request("read", body, "read-a", 200); !strings.Contains(got, `"changed":1`) {
			t.Fatal(got)
		}
	}
	if mail.changes.Load() != 1 {
		t.Fatal("duplicate read")
	}
	request("read", `{"all":true}`, "", 200)
	for _, bad := range []string{"{}", `{"mailIds":["a","a"]}`, `{"all":true,"mailIds":["a"]}`, `{"mailIds":["foreign"]}`} {
		request("read", bad, "", 400)
	}
	request("list", `{"playerId":"other"}`, "", 400)
	request("list", `{"limit":101}`, "", 400)
	if got := request("list", "{}", "", 200); !strings.Contains(got, `"mailId":"a"`) || !strings.Contains(got, `"claimed":false`) || !strings.Contains(got, `"sentAtUnix":123`) {
		t.Fatal(got)
	}
	if got := request("list", `{"unreadOnly":true}`, "", 200); !strings.Contains(got, `"items":[]`) {
		t.Fatal(got)
	}

	before := mail.changes.Load()
	for i := 0; i < 2; i++ {
		got := request("claim", body, "claim-a", 200)
		if !strings.Contains(got, `"balance":{"gold":30`) || !strings.Contains(got, `"mailIds":["a"]`) {
			t.Fatal(got)
		}
	}
	if mail.changes.Load() != before+1 {
		t.Fatal("duplicate claim")
	}
	request("claim", `{"all":true,"gold":500}`, "", 400)
	request("claim", `{"all":true}`, "", 200)
	request("delete-read", `{"all":true}`, "", 200)
	request("delete-read", "{}", "", 400)
}

func (s *mailBackend) ClaimMail(_ context.Context, r *pb.MailSelection) (*pb.MailReward, error) {
	s.changes.Add(1)
	return &pb.MailReward{PlayerId: r.PlayerId, MailIds: []string{"a"}, Gold: 15, BalanceGold: 30}, nil
}

func (s *mailBackend) DeleteRead(ctx context.Context, r *pb.MailSelection) (*pb.MailChange, error) {
	return s.ReadMail(ctx, r)
}
