package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"gateway/internal/service/auth"
	serverresponse "gateway/internal/service/html/serverResponse"
)

const maxTokenRequestBytes = 8 << 10

type CredentialRefresher interface {
	Rotate(context.Context, string) (auth.CredentialPair, error)
	Revoke(context.Context, string) (auth.RevokedLoginSession, error)
}

type RefreshHandler struct{ tokens CredentialRefresher }

func NewRefreshHandler(tokens CredentialRefresher) *RefreshHandler {
	return &RefreshHandler{tokens: tokens}
}

func (h *RefreshHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeTokenRequest(w, r, &request); err != nil || strings.TrimSpace(request.RefreshToken) == "" {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if h.tokens == nil {
		http.Error(w, "Authentication service unavailable", http.StatusServiceUnavailable)
		return
	}
	pair, err := h.tokens.Rotate(r.Context(), request.RefreshToken)
	if err != nil {
		if errors.Is(err, auth.ErrRefreshTokenStore) {
			http.Error(w, "Authentication service unavailable", http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, auth.ErrRefreshTokenInvalid) || errors.Is(err, auth.ErrRefreshTokenReplay) {
			http.Error(w, "Invalid refresh token", http.StatusUnauthorized)
			return
		}
		http.Error(w, "Unable to issue credentials", http.StatusInternalServerError)
		return
	}
	writeCredentials(w, pair)
}

type LogoutHandler struct {
	tokens      CredentialRefresher
	connections interface{ DisconnectSession(string, string) bool }
}

func NewLogoutHandler(tokens CredentialRefresher, connections interface{ DisconnectSession(string, string) bool }) *LogoutHandler {
	return &LogoutHandler{tokens: tokens, connections: connections}
}

func (h *LogoutHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeTokenRequest(w, r, &request); err != nil || strings.TrimSpace(request.RefreshToken) == "" {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if h.tokens == nil {
		http.Error(w, "Authentication service unavailable", http.StatusServiceUnavailable)
		return
	}
	loginSession, err := h.tokens.Revoke(r.Context(), request.RefreshToken)
	if err != nil {
		http.Error(w, "Authentication service unavailable", http.StatusServiceUnavailable)
		return
	}
	if loginSession.AccountID != "" && loginSession.SessionID != "" && h.connections != nil {
		h.connections.DisconnectSession(loginSession.AccountID, loginSession.SessionID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeTokenRequest(w http.ResponseWriter, r *http.Request, target any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxTokenRequestBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxTokenRequestBytes {
		return errors.New("request body too large")
	}
	if err := json.Unmarshal(body, target); err != nil {
		return err
	}
	return nil
}

func writeCredentials(w http.ResponseWriter, pair auth.CredentialPair) {
	setNoStore(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(serverresponse.LoginResponse{
		Success: true, AccessToken: pair.AccessToken.Value, SessionID: pair.AccessToken.Value, LoginSessionID: pair.SessionID,
		RefreshToken: pair.RefreshToken.Token, TokenType: "Bearer",
		ExpiresAt: pair.AccessToken.ExpiresAt, ExpiresIn: int64(pair.AccessToken.ExpiresIn.Seconds()),
	})
}

func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}
