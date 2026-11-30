package integrationtest

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"gateway/internal/adapter/redisstore"
	sessionlogin "gateway/internal/service/html/sessionLogin"
	"github.com/redis/go-redis/v9"
)

func TestSessionLoginHandlerAcceptsAndRejectsSessionIDs(t *testing.T) {
	client := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Set(t.Context(), "session:valid-session", "session_account:alice", 0).Err(); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	handler := sessionlogin.NewHandler(redisstore.NewHTTPStore(client))
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "valid session", body: `{"sessionId":"valid-session"}`, wantStatus: 200, wantBody: `"success":true`},
		{name: "unknown session", body: `{"sessionId":"missing-session"}`, wantStatus: 401, wantBody: "Invalid session ID or session expired"},
		{name: "invalid JSON", body: `{"sessionId":`, wantStatus: 400, wantBody: "Invalid request body"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("POST", "/login_session", strings.NewReader(test.body)))
			if response.Code != test.wantStatus || !strings.Contains(response.Body.String(), test.wantBody) {
				t.Fatalf("response = (%d, %q), want (%d, %q)", response.Code, response.Body.String(), test.wantStatus, test.wantBody)
			}
			if test.name == "valid session" {
				var body map[string]any
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatalf("success response is invalid JSON: %v", err)
				}
				if body["success"] != true {
					t.Fatalf("success response = %#v, want success=true", body)
				}
			}
		})
	}
}

func TestSessionLoginHandlerReturnsUnavailableWhenRedisIsDown(t *testing.T) {
	client := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		MaxRetries:   -1,
		DialTimeout:  100_000_000,
		ReadTimeout:  100_000_000,
		WriteTimeout: 100_000_000,
	})
	t.Cleanup(func() { _ = client.Close() })
	response := httptest.NewRecorder()

	sessionlogin.NewHandler(redisstore.NewHTTPStore(client)).ServeHTTP(
		response,
		httptest.NewRequest("POST", "/login_session", strings.NewReader(`{"sessionId":"session-1"}`)),
	)

	if response.Code != 503 || !strings.Contains(response.Body.String(), "Session service unavailable") {
		t.Fatalf("response = (%d, %q), want 503 Session service unavailable", response.Code, response.Body.String())
	}
}
