package integrationtest

import (
	"context"
	"encoding/json"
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
	"testing"
	"time"
)

type directoryServer struct {
	pb.UnimplementedUserDataServiceServer
}

func (directoryServer) ResolvePlayerId(_ context.Context, r *pb.PlayerIdRequest) (*pb.PlayerIdResponse, error) {
	for account, id := range map[string]string{"private-a": "123456789012", "private-b": "234567890123", "private-c": "345678901234"} {
		if r.GetAccountId() == account || r.GetPlayerId() == id {
			return &pb.PlayerIdResponse{PlayerId: id, AccountId: account}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "unknown")
}
func (directoryServer) GetPlayerProgress(_ context.Context, r *pb.PlayerProgressRequest) (*pb.PlayerProgressResponse, error) {
	return &pb.PlayerProgressResponse{PlayerId: r.GetPlayerId(), Level: 5, Experience: 77, RankedPoints: 1001, SoloLeaguePoints: 300}, nil
}

func TestDirectoryVisibilityAndSearch(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterUserDataServiceServer(s, directoryServer{})
		pb.RegisterAssetServiceServer(s, assetServer{})
	})
	c, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	cache := miniredis.RunT(t)
	db := newTestRedisClient(cache.Addr())
	t.Cleanup(func() { _ = db.Close() })
	tokens := testJWTService(t)
	h := router.NewHTTPRouter(c, db, nil, 2*time.Second, tokens, nil, nil)
	request := func(account, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if account != "" {
			token, err := tokens.Issue(account)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token.Value)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s status %d, want %d", path, rec.Code, want)
		}
		result := rec.Body.String()
		if strings.HasPrefix(path, "/players/") {
			for _, key := range []string{"private-", "experience", "accountId", "soloLeaguePoints", "duoLeaguePoints"} {
				if strings.Contains(result, key) {
					t.Fatalf("private field %s in %s", key, path)
				}
			}
		}
		return result
	}
	search := func(q string, offset int) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"query": q, "offset": offset, "limit": 1})
		return request("private-c", "/players/search", string(b), 200)
	}
	request("", "/players/search", `{"query":"a"}`, 401)
	request("private-a", "/players/search", `{"query":"","limit":999}`, 400)
	request("private-a", "/players/profile", `{"playerId":"999999999999"}`, 404)
	if err := cache.Set("profile:bio:v1:private-a", `{"nickname":"Test星"}`); err != nil {
		t.Fatal(err)
	}
	request("private-b", "/profile/themes", `{"saveBio":true,"nickname":"Test星","signature":"你好","save":true,"card":2}`, 200)
	if page := search("eST", 0); !strings.Contains(page, "123456789012") || !strings.Contains(page, `"hasMore":true`) {
		t.Fatal(page)
	}
	if page := search("星", 1); !strings.Contains(page, "234567890123") || !strings.Contains(page, `"hasMore":false`) {
		t.Fatal(page)
	}
	profile := request("private-c", "/players/profile", `{"playerId":"234567890123"}`, 200)
	for _, key := range []string{`"card":2`, `"signature":"你好"`, `"level":5`, `"rankedPoints":1001`} {
		if !strings.Contains(profile, key) {
			t.Fatal(profile)
		}
	}
	for _, account := range []string{"private-a", "private-b", "private-c"} {
		request(account, "/profile/themes", `{"saveBio":true,"nickname":"234567890123"}`, 200)
	}
	if page := search("星", 0); !strings.Contains(page, `"items":[]`) {
		t.Fatal(page)
	}
	for i, id := range []string{"234567890123", "123456789012", "345678901234"} {
		if page := search("234567890123", i); !strings.Contains(page, `"playerId":"`+id+`"`) {
			t.Fatalf("page %d: %s", i, page)
		}
	}
}
