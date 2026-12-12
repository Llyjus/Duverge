package integrationtest

import (
	"gateway/internal/middleware"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sessionlogin "gateway/internal/service/html/sessionLogin"
	"github.com/golang-jwt/jwt/v5"
)

func TestLegacySessionLoginRouteValidatesJWTWithoutRedis(t *testing.T) {
	tokens := testJWTService(t)
	issued, err := tokens.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject: "alice", Issuer: "gateway-test", Audience: jwt.ClaimStrings{"game-test"}, ID: "expired-jti",
		IssuedAt: jwt.NewNumericDate(now.Add(-2 * time.Hour)), ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour)),
	}).SignedString([]byte("integration-test-secret-with-at-least-32-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	handler := middleware.JWTWithLegacyBodyToken(tokens, sessionlogin.NewHandler())
	tests := []struct {
		name       string
		body       string
		authorize  string
		wantStatus int
	}{
		{name: "legacy sessionId now carries JWT", body: `{"sessionId":"` + issued.Value + `"}`, wantStatus: http.StatusOK},
		{name: "bearer token", body: `{}`, authorize: "Bearer " + issued.Value, wantStatus: http.StatusOK},
		{name: "missing token", body: `{}`, wantStatus: http.StatusUnauthorized},
		{name: "invalid token", body: `{"sessionId":"invalid"}`, wantStatus: http.StatusUnauthorized},
		{name: "expired token", body: `{"sessionId":"` + expired + `"}`, wantStatus: http.StatusUnauthorized},
		{name: "malformed JSON", body: `{"sessionId":`, wantStatus: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/login_session", strings.NewReader(test.body))
			if test.authorize != "" {
				request.Header.Set("Authorization", test.authorize)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("response=(%d,%q), want status %d", response.Code, response.Body.String(), test.wantStatus)
			}
		})
	}
}
