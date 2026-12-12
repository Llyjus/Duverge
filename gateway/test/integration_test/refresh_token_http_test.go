package integrationtest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gateway/internal/service/auth"
	authhttp "gateway/internal/service/html/auth"
)

func refreshRequest(handler http.Handler, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refreshToken":"`+token+`"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeCredentialPair(t *testing.T, response *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		TokenType    string `json:"tokenType"`
		ExpiresIn    int64  `json:"expiresIn"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode credentials: %v: %s", err, response.Body.String())
	}
	if body.AccessToken == "" || body.RefreshToken == "" || body.TokenType != "Bearer" || body.ExpiresIn <= 0 {
		t.Fatalf("incomplete credentials response: %+v", body)
	}
	return body.AccessToken, body.RefreshToken
}

func TestRefreshEndpointRotatesTokensAndReplayRevokesFamily(t *testing.T) {
	access := testJWTService(t)
	manager, _ := testRefreshManager(t, access)
	initial, err := manager.Issue(context.Background(), "account-42")
	if err != nil {
		t.Fatal(err)
	}
	handler := authhttp.NewRefreshHandler(manager)
	response := refreshRequest(handler, initial.Token)
	if response.Code != http.StatusOK {
		t.Fatalf("refresh status=%d body=%s", response.Code, response.Body.String())
	}
	newAccess, newRefresh := decodeCredentialPair(t, response)
	claims, err := access.Validate(newAccess)
	if err != nil || claims.Subject != "account-42" {
		t.Fatalf("new access claims=(%+v,%v), want account-42", claims, err)
	}
	if newRefresh == initial.Token {
		t.Fatal("rotation returned the old refresh token")
	}
	if response = refreshRequest(handler, initial.Token); response.Code != http.StatusUnauthorized {
		t.Fatalf("replayed old token status=%d, want 401", response.Code)
	}
	if response = refreshRequest(handler, newRefresh); response.Code != http.StatusUnauthorized {
		t.Fatalf("family token after replay status=%d, want 401", response.Code)
	}
}

func TestRefreshEndpointRejectsExpiredAndMalformedTokens(t *testing.T) {
	access := testJWTService(t)
	manager, store := testRefreshManager(t, access)
	credential, err := manager.Issue(context.Background(), "account")
	if err != nil {
		t.Fatal(err)
	}
	hash := auth.HashRefreshToken(credential.Token)
	store.mu.Lock()
	record := store.records[hash]
	record.ExpiresAt = time.Now().Add(-time.Second)
	store.records[hash] = record
	store.mu.Unlock()
	handler := authhttp.NewRefreshHandler(manager)
	if response := refreshRequest(handler, credential.Token); response.Code != http.StatusUnauthorized {
		t.Fatalf("expired refresh status=%d, want 401", response.Code)
	}
	if response := refreshRequest(handler, "malformed"); response.Code != http.StatusUnauthorized {
		t.Fatalf("malformed refresh status=%d, want 401", response.Code)
	}
	for _, body := range []string{"", "{}", "{bad"} {
		response := httptest.NewRecorder()
		authhttp.NewRefreshHandler(manager).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(body)))
		if response.Code != http.StatusBadRequest {
			t.Errorf("body %q status=%d, want 400", body, response.Code)
		}
	}
}

func TestRefreshEndpointMapsStoreFailureToServiceUnavailable(t *testing.T) {
	manager, store := testRefreshManager(t, testJWTService(t))
	store.err = errors.New("Redis unavailable")
	response := refreshRequest(authhttp.NewRefreshHandler(manager), strings.Repeat("A", 43))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("store failure status=%d, want 503", response.Code)
	}
}

func TestConcurrentRefreshRequestsCannotBothSucceed(t *testing.T) {
	manager, _ := testRefreshManager(t, testJWTService(t))
	credential, err := manager.Issue(context.Background(), "account")
	if err != nil {
		t.Fatal(err)
	}
	handler := authhttp.NewRefreshHandler(manager)
	const concurrentRequests = 12
	responses := make(chan int, concurrentRequests)
	var wg sync.WaitGroup
	for range concurrentRequests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			responses <- refreshRequest(handler, credential.Token).Code
		}()
	}
	wg.Wait()
	close(responses)
	successes := 0
	for status := range responses {
		if status == http.StatusOK {
			successes++
		} else if status != http.StatusUnauthorized {
			t.Errorf("unexpected concurrent refresh status=%d", status)
		}
	}
	if successes != 1 {
		t.Fatalf("successful concurrent refreshes=%d, want exactly 1", successes)
	}
}

type disconnectRecorder struct {
	mu         sync.Mutex
	identities []auth.RevokedLoginSession
}

func (r *disconnectRecorder) DisconnectSession(accountID, sessionID string) bool {
	r.mu.Lock()
	r.identities = append(r.identities, auth.RevokedLoginSession{AccountID: accountID, SessionID: sessionID})
	r.mu.Unlock()
	return true
}

func TestLogoutRevokesFamilyAndDisconnectsValidatedAccount(t *testing.T) {
	manager, _ := testRefreshManager(t, testJWTService(t))
	credential, err := manager.Issue(context.Background(), "trusted-account")
	if err != nil {
		t.Fatal(err)
	}
	disconnects := &disconnectRecorder{}
	handler := authhttp.NewLogoutHandler(manager, disconnects)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/auth/logout", strings.NewReader(`{"refreshToken":"`+credential.Token+`","accountId":"attacker"}`))
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d body=%s", response.Code, response.Body.String())
	}
	if len(disconnects.identities) != 1 || disconnects.identities[0].AccountID != "trusted-account" || disconnects.identities[0].SessionID != credential.SessionID {
		t.Fatalf("disconnect identities=%v, want server-validated account/session", disconnects.identities)
	}
	if _, err := manager.Rotate(context.Background(), credential.Token); err != auth.ErrRefreshTokenInvalid {
		t.Fatalf("refresh after logout error=%v, want invalid", err)
	}
}
