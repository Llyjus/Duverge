package unittest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/service/auth"
	authhttp "gateway/internal/service/html/auth"
)

type credentialRefresherFake struct {
	pair       auth.CredentialPair
	rotateErr  error
	accountID  string
	revokeErr  error
	rotateCall int
	revokeCall int
}

func (f *credentialRefresherFake) Rotate(context.Context, string) (auth.CredentialPair, error) {
	f.rotateCall++
	return f.pair, f.rotateErr
}
func (f *credentialRefresherFake) Revoke(context.Context, string) (auth.RevokedLoginSession, error) {
	f.revokeCall++
	if f.accountID == "" {
		return auth.RevokedLoginSession{}, f.revokeErr
	}
	return auth.RevokedLoginSession{AccountID: f.accountID, SessionID: "session-1"}, f.revokeErr
}

func TestRefreshHTTPHandlerCoversMethodPayloadAndServiceErrors(t *testing.T) {
	validBody := `{"refreshToken":"` + strings.Repeat("A", 43) + `"}`
	tests := []struct {
		name      string
		method    string
		body      string
		refresher *credentialRefresherFake
		want      int
	}{
		{name: "method not allowed", method: http.MethodGet, want: http.StatusMethodNotAllowed},
		{name: "malformed JSON", method: http.MethodPost, body: "{bad", refresher: &credentialRefresherFake{}, want: http.StatusBadRequest},
		{name: "empty token", method: http.MethodPost, body: `{}`, refresher: &credentialRefresherFake{}, want: http.StatusBadRequest},
		{name: "oversized body", method: http.MethodPost, body: strings.Repeat("x", 9<<10), refresher: &credentialRefresherFake{}, want: http.StatusBadRequest},
		{name: "service unavailable", method: http.MethodPost, body: validBody, want: http.StatusServiceUnavailable},
		{name: "invalid token", method: http.MethodPost, body: validBody, refresher: &credentialRefresherFake{rotateErr: auth.ErrRefreshTokenInvalid}, want: http.StatusUnauthorized},
		{name: "replay", method: http.MethodPost, body: validBody, refresher: &credentialRefresherFake{rotateErr: auth.ErrRefreshTokenReplay}, want: http.StatusUnauthorized},
		{name: "store unavailable", method: http.MethodPost, body: validBody, refresher: &credentialRefresherFake{rotateErr: auth.ErrRefreshTokenStore}, want: http.StatusServiceUnavailable},
		{name: "credential issuer error", method: http.MethodPost, body: validBody, refresher: &credentialRefresherFake{rotateErr: errors.New("issuer failure")}, want: http.StatusInternalServerError},
		{name: "success", method: http.MethodPost, body: validBody, refresher: &credentialRefresherFake{pair: auth.CredentialPair{
			AccessToken:  auth.IssuedToken{Value: "access", ExpiresAt: time.Now().Add(time.Minute), ExpiresIn: time.Minute},
			RefreshToken: auth.RefreshCredential{Token: strings.Repeat("B", 43)},
		}}, want: http.StatusOK},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var refresher authhttp.CredentialRefresher
			if test.refresher != nil {
				refresher = test.refresher
			}
			handler := authhttp.NewRefreshHandler(refresher)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(test.method, "/auth/refresh", strings.NewReader(test.body)))
			if response.Code != test.want {
				t.Fatalf("status=%d body=%q, want %d", response.Code, response.Body.String(), test.want)
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control=%q, want no-store", response.Header().Get("Cache-Control"))
			}
			if test.refresher != nil && (test.method != http.MethodPost || test.want == http.StatusBadRequest) && test.refresher.rotateCall != 0 {
				t.Errorf("Rotate called %d times for rejected request", test.refresher.rotateCall)
			}
		})
	}
}

type disconnectFake struct{ identities []auth.RevokedLoginSession }

func (d *disconnectFake) DisconnectSession(userID, sessionID string) bool {
	d.identities = append(d.identities, auth.RevokedLoginSession{AccountID: userID, SessionID: sessionID})
	return true
}

func TestLogoutHTTPHandlerRevokesAndDisconnectsOnlyKnownIdentity(t *testing.T) {
	body := `{"refreshToken":"` + strings.Repeat("A", 43) + `","accountId":"untrusted"}`
	tests := []struct {
		name      string
		method    string
		body      string
		refresher *credentialRefresherFake
		want      int
	}{
		{name: "method not allowed", method: http.MethodGet, want: http.StatusMethodNotAllowed},
		{name: "malformed request", method: http.MethodPost, body: "{bad", refresher: &credentialRefresherFake{}, want: http.StatusBadRequest},
		{name: "empty refresh token", method: http.MethodPost, body: `{}`, refresher: &credentialRefresherFake{}, want: http.StatusBadRequest},
		{name: "service unavailable", method: http.MethodPost, body: body, want: http.StatusServiceUnavailable},
		{name: "store error", method: http.MethodPost, body: body, refresher: &credentialRefresherFake{revokeErr: auth.ErrRefreshTokenStore}, want: http.StatusServiceUnavailable},
		{name: "unknown token logout is idempotent", method: http.MethodPost, body: body, refresher: &credentialRefresherFake{}, want: http.StatusNoContent},
		{name: "known token closes account session", method: http.MethodPost, body: body, refresher: &credentialRefresherFake{accountID: "trusted"}, want: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			disconnects := &disconnectFake{}
			response := httptest.NewRecorder()
			var refresher authhttp.CredentialRefresher
			if test.refresher != nil {
				refresher = test.refresher
			}
			authhttp.NewLogoutHandler(refresher, disconnects).ServeHTTP(response, httptest.NewRequest(test.method, "/auth/logout", strings.NewReader(test.body)))
			if response.Code != test.want {
				t.Fatalf("status=%d body=%q, want %d", response.Code, response.Body.String(), test.want)
			}
			if test.refresher != nil && (test.method != http.MethodPost || test.want == http.StatusBadRequest) && test.refresher.revokeCall != 0 {
				t.Errorf("Revoke called %d times for rejected request", test.refresher.revokeCall)
			}
			if test.name == "known token closes account session" && (len(disconnects.identities) != 1 || disconnects.identities[0] != (auth.RevokedLoginSession{AccountID: "trusted", SessionID: "session-1"})) {
				t.Errorf("disconnected identities=%v, want trusted/session-1", disconnects.identities)
			}
			if test.name != "known token closes account session" && len(disconnects.identities) != 0 {
				t.Errorf("unexpected disconnect identities=%v", disconnects.identities)
			}
		})
	}
}
