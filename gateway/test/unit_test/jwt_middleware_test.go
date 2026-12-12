package unittest

import (
	"context"
	"encoding/json"
	"errors"
	"gateway/internal/middleware"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
)

const testLegacyBodyLimit = 1 << 20

type middlewareFailingReader struct{}

func (middlewareFailingReader) Read([]byte) (int, error) {
	return 0, errors.New("injected read failure")
}

func TestJWTHTTPMiddlewareAuthorizesAndUsesVerifiedIdentity(t *testing.T) {
	service := testTokenService(t)
	issued, err := service.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		userID, ok := middleware.UserIDFromContext(r.Context())
		if !ok || userID != "alice" {
			t.Errorf("context identity = (%q,%v), want alice", userID, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.Header.Set("Authorization", "Bearer "+issued.Value)
	response := httptest.NewRecorder()
	middleware.JWT(service, protected).ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || calls != 1 {
		t.Fatalf("response=(%d,%q), handler calls=%d", response.Code, response.Body.String(), calls)
	}
	if _, ok := middleware.UserIDFromContext(context.Background()); ok {
		t.Fatal("empty context unexpectedly contained an identity")
	}
}

func TestJWTHTTPMiddlewareRejectsMissingMalformedAndInvalidTokens(t *testing.T) {
	service := testTokenService(t)
	calls := 0
	handler := middleware.JWT(service, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	for _, test := range []struct {
		name   string
		header string
	}{
		{"missing", ""}, {"wrong scheme", "Basic abc"}, {"missing bearer value", "Bearer"},
		{"too many fields", "Bearer one two"}, {"invalid token", "Bearer not.a.jwt"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			if test.header != "" {
				request.Header.Set("Authorization", test.header)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized || calls != 0 || response.Header().Get("WWW-Authenticate") == "" {
				t.Fatalf("response=(%d,%q), calls=%d", response.Code, response.Body.String(), calls)
			}
		})
	}

	var nilService *auth.JWTService
	response := httptest.NewRecorder()
	middleware.JWT(nilService, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ })).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusUnauthorized || calls != 0 {
		t.Fatalf("nil service response=(%d,%q), calls=%d", response.Code, response.Body.String(), calls)
	}
}

func TestJWTHTTPMiddlewareRejectsExpiredToken(t *testing.T) {
	now := time.Now().UTC()
	claims := auth.JWTClaims{RegisteredClaims: jwt.RegisteredClaims{
		Subject: "alice", Issuer: "gateway-test", Audience: jwt.ClaimStrings{"game-test"}, ID: "expired-jti",
		IssuedAt: jwt.NewNumericDate(now.Add(-2 * time.Hour)), ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour)),
	}}
	expired := signJWTClaims(t, claims, []byte(unitJWTSecret), jwt.SigningMethodHS256)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer "+expired)
	response := httptest.NewRecorder()
	calls := 0
	middleware.JWT(testTokenService(t), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ })).ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || calls != 0 {
		t.Fatalf("expired-token response=(%d,%q), calls=%d", response.Code, response.Body.String(), calls)
	}
}

func TestLegacyBodyJWTMiddlewarePreservesBodyAndBearerTakesPrecedence(t *testing.T) {
	service := testTokenService(t)
	alice, err := service.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := service.Issue("bob")
	if err != nil {
		t.Fatal(err)
	}
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, _ := middleware.UserIDFromContext(r.Context())
		var body struct {
			UserID string `json:"userId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("downstream body decode: %v", err)
		}
		if body.UserID != "attacker" {
			t.Errorf("body userId = %q, want untrusted attacker value", body.UserID)
		}
		_, _ = w.Write([]byte(userID))
	})
	handler := middleware.JWTWithLegacyBodyToken(service, protected)
	body := `{"sessionId":"` + alice.Value + `","userId":"attacker"}`
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "alice" {
		t.Fatalf("legacy token response=(%d,%q)", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+bob.Value)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "bob" {
		t.Fatalf("Bearer precedence response=(%d,%q)", response.Code, response.Body.String())
	}
}

func TestLegacyBodyJWTMiddlewareHandlesMissingMalformedOversizedAndReadError(t *testing.T) {
	service := testTokenService(t)
	calls := 0
	handler := middleware.JWTWithLegacyBodyToken(service, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	for _, test := range []struct {
		name string
		body string
		want int
	}{
		{"missing token", `{"type":"createRoom"}`, http.StatusUnauthorized},
		{"oversized body", `{"sessionId":"` + strings.Repeat("x", testLegacyBodyLimit) + `"}`, http.StatusRequestEntityTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body)))
			if response.Code != test.want || calls != 0 {
				t.Fatalf("response=(%d,%q), handler calls=%d", response.Code, response.Body.String(), calls)
			}
		})
	}

	malformedCalled := false
	malformedHandler := middleware.JWTWithLegacyBodyToken(service, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		malformedCalled = true
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Errorf("read restored malformed body: %v", err)
		}
		http.Error(w, "Invalid request body", http.StatusBadRequest)
	}))
	response := httptest.NewRecorder()
	malformedHandler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"sessionId":`)))
	if response.Code != http.StatusBadRequest || !malformedCalled {
		t.Fatalf("malformed-body response=(%d,%q), downstream called=%v", response.Code, response.Body.String(), malformedCalled)
	}

	readErrorCalled := false
	readErrorHandler := middleware.JWTWithLegacyBodyToken(service, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { readErrorCalled = true }))
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Body = io.NopCloser(middlewareFailingReader{})
	response = httptest.NewRecorder()
	readErrorHandler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized || readErrorCalled {
		t.Fatalf("read-error response=(%d,%q), downstream called=%v", response.Code, response.Body.String(), readErrorCalled)
	}

	nilBodyResponse := httptest.NewRecorder()
	handler.ServeHTTP(nilBodyResponse, &http.Request{Method: http.MethodPost, Header: make(http.Header)})
	if nilBodyResponse.Code != http.StatusUnauthorized {
		t.Fatalf("nil-body response=(%d,%q)", nilBodyResponse.Code, nilBodyResponse.Body.String())
	}
}
