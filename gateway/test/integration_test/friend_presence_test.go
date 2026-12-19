package integrationtest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/client/userdata"
	"gateway/internal/router"
	pb "gateway/proto/userdata/gen"

	"github.com/alicebob/miniredis/v2"
	"google.golang.org/grpc"
)

func TestFriendPresenceAndList(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterUserDataServiceServer(s, directoryServer{})
		pb.RegisterFriendServiceServer(s, &friendBackend{})
	})
	users, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer users.Close()
	cache := miniredis.RunT(t)
	db := newTestRedisClient(cache.Addr())
	defer db.Close()
	jwt := testJWTService(t)
	token, err := jwt.Issue("private-a")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(users, db, nil, time.Second, jwt, nil, nil)
	request := func(t *testing.T, path, body string, authenticated bool, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if authenticated {
			r.Header.Set("Authorization", "Bearer "+token.Value)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		text := rec.Body.String()
		if rec.Code != want {
			t.Fatalf("%s HTTP %d, want %d: %s", path, rec.Code, want, text)
		}
		for _, private := range []string{"private-", "roomId", "room_id", "hidden-room", "accountId", "account_id", "session:", "345678901234"} {
			if strings.Contains(text, private) {
				t.Fatalf("%s leaked %q: %s", path, private, text)
			}
		}
		return text
	}
	const sessionKey = "session_account:private-b"
	const statusKey = "user_status:private-b"
	const playing = `{"user_id":"private-b","status":"in_game","room_id":"hidden-room"}`
	for _, path := range []string{"/friends/presence", "/friends/list"} {
		t.Run(path, func(t *testing.T) {
			request(t, path, "{}", false, http.StatusUnauthorized)
			request(t, path, `{"ids":["345678901234"]}`, true, http.StatusBadRequest)
			for _, tc := range []struct {
				name, raw string
				connected bool
				want      int
			}{
				{"offline", "", false, 0},
				{"lobby", `{"user_id":"private-b","status":"in_lobby"}`, true, 1},
				{"room", `{"user_id":"private-b","status":"in_room","room_id":"hidden-room"}`, true, 1},
				{"playing", playing, true, 2},
				{"disconnected", `{"user_id":"private-b","status":"in_game","room_id":"hidden-room","connection_status":"disconnected"}`, true, 0},
				{"stale", playing, false, 0},
			} {
				cache.Del(statusKey)
				cache.Del(sessionKey)
				if tc.raw != "" {
					if err := cache.Set(statusKey, tc.raw); err != nil {
						t.Fatal(err)
					}
				}
				if tc.connected {
					if err := cache.Set(sessionKey, "session:connection-b"); err != nil {
						t.Fatal(err)
					}
				}
				body := "{}"
				if tc.connected {
					body = `{"offset":0,"limit":20}`
				}
				text := request(t, path, body, true, http.StatusOK)
				var response struct {
					Items []struct {
						PlayerID string `json:"playerId"`
						Status   *int   `json:"status"`
					} `json:"items"`
				}
				if err := json.Unmarshal([]byte(text), &response); err != nil {
					t.Fatal(err)
				}
				if len(response.Items) != 1 || response.Items[0].PlayerID != "234567890123" || response.Items[0].Status == nil || *response.Items[0].Status != tc.want {
					t.Errorf("%s: expected one friend with status %d, got %s", tc.name, tc.want, text)
				}
			}
		})
	}
}
