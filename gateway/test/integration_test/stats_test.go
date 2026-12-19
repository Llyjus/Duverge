package integrationtest

import (
	"context"
	"gateway/internal/client/userdata"
	"gateway/internal/router"
	pb "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type statsServer struct{ directoryServer }

func (statsServer) GetPlayerProgress(_ context.Context, r *pb.PlayerProgressRequest) (*pb.PlayerProgressResponse, error) {
	rank := int32(2)
	return &pb.PlayerProgressResponse{PlayerId: r.PlayerId, Level: 3, Experience: 98, RankedPosition: &rank, RankedPoints: 3500}, nil
}
func (statsServer) RecentMatches(_ context.Context, r *pb.RecentMatchesRequest) (*pb.RecentMatchesResponse, error) {
	result := &pb.RecentMatchesResponse{PlayerId: r.PlayerId}
	if r.Offset == 0 {
		result.Matches = []*pb.RecentMatch{{RoomType: "ranked", GameMode: "solo", EndedAtUnix: 1700000000, Rank: 2, TeamId: 1, WinnerTeamId: 2, Players: []*pb.PublicStanding{{PlayerId: "123456789012", TeamId: 1, Rank: 2}, {PlayerId: "234567890123", TeamId: 2, Rank: 1}}}}
	}
	return result, nil
}
func TestRankAndHistory(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) { pb.RegisterUserDataServiceServer(s, statsServer{}) })
	c, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	jwt := testJWTService(t)
	token, err := jwt.Issue("private-a")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(c, nil, nil, time.Second, jwt, nil, nil)
	request := func(path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		result := rec.Body.String()
		if rec.Code != want || strings.Contains(result, "private-") || strings.Contains(result, "experience") {
			t.Fatalf("%d: %s", rec.Code, result)
		}
		return result
	}
	if p := request("/rank/position", "{}", 200); !strings.Contains(p, `"rankedPosition":2`) {
		t.Fatal(p)
	}
	if m := request("/matches/recent", `{"playerId":"123456789012"}`, 200); !strings.Contains(m, `"endedAtUnix":1700000000`) || !strings.Contains(m, `"rank":2`) {
		t.Fatal(m)
	}
	if p := request("/matches/recent", `{"offset":1}`, 200); !strings.Contains(p, `"recentMatches":[]`) {
		t.Fatal(p)
	}
	request("/matches/recent", `{"limit":21}`, 400)
	request("/matches/recent", `{"playerId":"999999999999"}`, 404)
	request("/matches/recent", `{"playerId":"345678901234"}`, 503)
}
