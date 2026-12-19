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

type lobbyServer struct{ successfulHTTPUserData }

func (lobbyServer) ResolvePlayerId(_ context.Context, r *pb.PlayerIdRequest) (*pb.PlayerIdResponse, error) {
	if r.GetAccountId() != "account" {
		return nil, status.Error(codes.NotFound, "unknown")
	}
	return &pb.PlayerIdResponse{PlayerId: "123456789012", AccountId: "account"}, nil
}
func (lobbyServer) GetPlayerProgress(_ context.Context, r *pb.PlayerProgressRequest) (*pb.PlayerProgressResponse, error) {
	if r.GetPlayerId() != "123456789012" {
		return nil, status.Error(codes.NotFound, "unknown")
	}
	return &pb.PlayerProgressResponse{PlayerId: r.GetPlayerId(), Level: 4, Experience: 12, RankedPoints: 3000, SoloLeaguePoints: 15, DuoLeaguePoints: 21}, nil
}

func TestLobbyMeLoginAndRefresh(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) { pb.RegisterUserDataServiceServer(s, lobbyServer{}) })
	c, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	db := newTestRedisClient(miniredis.RunT(t).Addr())
	t.Cleanup(func() { _ = db.Close() })
	tokens := testJWTService(t)
	refresh, _ := testRefreshManager(t, tokens)
	h := router.NewHTTPRouter(c, db, nil, 2*time.Second, tokens, refresh, nil)
	post := func(path, body, token string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s status %d, want %d", path, rec.Code, want)
		}
		if want != 200 {
			return nil
		}
		if path == "/lobby/me" && rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable profile")
		}
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	post("/lobby/me", "{}", "", 401)
	login := post("/login", `{"type":"login","accountId":"account","password":"password"}`, "", 200)
	check := func(token string) {
		t.Helper()
		post("/lobby/me", `{"playerId":"999999999999"}`, token, 400)
		post("/lobby/me", `{}{}`, token, 400)
		p := post("/lobby/me", "{}", token, 200)
		if len(p) != 10 || p["gold"] != nil || p["ore"] != nil || p["playerId"] != "123456789012" || p["level"] != 4.0 || p["experience"] != 12.0 ||
			p["rankedPoints"] != 3000.0 || p["soloLeaguePoints"] != 15.0 || p["duoLeaguePoints"] != 21.0 ||
			p["rankedPosition"] != nil || p["experienceToNextLevel"] != nil {
			t.Fatalf("profile mismatch: %v", p)
		}
	}
	check(login["accessToken"].(string))
	b, _ := json.Marshal(map[string]any{"refreshToken": login["refreshToken"]})
	rotated := post("/auth/refresh", string(b), "", 200)
	check(rotated["accessToken"].(string))
	unknown, err := tokens.Issue("deleted")
	if err != nil {
		t.Fatal(err)
	}
	post("/lobby/me", "{}", unknown.Value, 404)
}
