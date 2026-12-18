package login

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	internalerrors "gateway/internal/errors"
	"gateway/internal/metrics"
	"gateway/internal/service/auth"
	"gateway/internal/service/html/port"
	serverresponse "gateway/internal/service/html/serverResponse"
	"gateway/internal/service/httpidempotency"
	userdatapb "gateway/proto/userdata/gen"
	"net/http"
	"time"
)

type UserDataService interface {
	UserLogin(context.Context, *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error)
	UserRegistration(context.Context, *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error)
}

type TokenIssuer interface {
	Issue(userID string) (auth.IssuedToken, error)
}

type RefreshTokenIssuer interface {
	IssueSession(context.Context, string, string, auth.IssuedToken) (auth.RefreshCredential, error)
}

type Handler struct {
	limits      *rateLimits
	inflight    chan struct{}
	users       UserDataService
	messageIDs  port.MessageIDGenerator
	tokens      TokenIssuer
	refresh     RefreshTokenIssuer
	idempotency *httpidempotency.Coordinator
	retention   httpidempotency.Retention
}

func NewHandler(users UserDataService, messageIDs port.MessageIDGenerator, tokens TokenIssuer, refreshIssuers ...RefreshTokenIssuer) *Handler {
	var coordinator *httpidempotency.Coordinator
	if store, ok := messageIDs.(httpidempotency.Store); ok {
		coordinator = httpidempotency.NewCoordinator(store)
	}
	var refresh RefreshTokenIssuer
	if len(refreshIssuers) > 0 {
		refresh = refreshIssuers[0]
	}
	return &Handler{
		inflight: make(chan struct{}, positiveEnv("AUTH_MAX_INFLIGHT", 210)),
		users:    users, messageIDs: messageIDs, tokens: tokens,
		refresh:     refresh,
		idempotency: coordinator, retention: httpidempotency.RetentionFromEnv(),
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	operation := "unknown"
	defer func() {
		if operation != "unknown" {
			metrics.RequestDuration.WithLabelValues("gateway", operation, "http_total").Observe(time.Since(started).Seconds())
		}
	}()

	var req struct {
		Type     string `json:"type"`
		Username string `json:"accountId"`
		Password string `json:"password"`
		DeviceID string `json:"deviceId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		httpidempotency.Write(w, textResponse(http.StatusBadRequest, "Invalid request body"))
		return
	}
	if req.Type != "login" && req.Type != "register" {
		httpidempotency.Write(w, textResponse(http.StatusBadRequest, "Invalid request type"))
		return
	}
	operation = req.Type
	if h.limits != nil && !h.limits.admit(w, r, operation, req.Username) {
		return
	}
	// Avoid creating more downstream RPCs than the default 10 active
	// plus 200 queued operations. Both routes share this per-Gateway budget.
	select {
	case h.inflight <- struct{}{}:
		defer func() { <-h.inflight }()
	default:
		writeResult(w, textResponse(http.StatusServiceUnavailable, "Authentication service busy"))
		return
	}
	if req.Type == "login" {
		h.handleLogin(w, r, req.Username, req.Password, req.DeviceID)
		return
	}
	h.handleRegister(w, r, req.Username, req.Password)
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request, accountID, password, deviceID string) {
	if accountID == "" || password == "" {
		httpidempotency.Write(w, textResponse(http.StatusBadRequest, "Account and password are required"))
		return
	}
	if h.tokens == nil {
		httpidempotency.Write(w, textResponse(http.StatusServiceUnavailable, "Authentication service unavailable"))
		return
	}
	if h.messageIDs == nil {
		httpidempotency.Write(w, textResponse(http.StatusServiceUnavailable, "Request ID service unavailable"))
		return
	}

	// UserData requires a Gateway-reserved Message ID for its business
	// idempotency workflow. This Redis reservation is separate from JWT
	// authentication; tokens are never stored or validated in Redis.
	messageID, err := h.messageIDs.GenerateMessageID(r.Context())
	if err != nil {
		writeResult(w, mapUserDataError("login", err))
		return
	}
	authenticated, err := login(h.users, r.Context(), accountID, password, messageID)
	if err != nil {
		writeResult(w, mapUserDataError("login", err))
		return
	}
	if !authenticated {
		httpidempotency.Write(w, textResponse(http.StatusUnauthorized, "Invalid username or password"))
		return
	}
	issued, err := h.tokens.Issue(accountID)
	if err != nil {
		httpidempotency.Write(w, textResponse(http.StatusInternalServerError, "Unable to issue access token"))
		return
	}
	if h.refresh == nil {
		httpidempotency.Write(w, textResponse(http.StatusServiceUnavailable, "Authentication service unavailable"))
		return
	}
	refresh, err := h.refresh.IssueSession(r.Context(), accountID, deviceID, issued)
	if err != nil {
		httpidempotency.Write(w, textResponse(http.StatusServiceUnavailable, "Authentication service unavailable"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	httpidempotency.Write(w, httpidempotency.JSONResponse(http.StatusOK, serverresponse.LoginResponse{
		Success: true, AccessToken: issued.Value, SessionID: issued.Value, LoginSessionID: refresh.SessionID, RefreshToken: refresh.Token,
		TokenType: "Bearer", ExpiresAt: issued.ExpiresAt, ExpiresIn: int64(issued.ExpiresIn.Seconds()),
	}))
}

func (h *Handler) handleRegister(w http.ResponseWriter, r *http.Request, accountID, password string) {
	payloadHash, err := httpidempotency.PayloadHash(r.Method, r.URL.Path, "register", struct {
		AccountID string `json:"accountId"`
		Password  string `json:"password"`
	}{accountID, password})
	if err != nil {
		httpidempotency.Write(w, textResponse(http.StatusBadRequest, "Invalid request body"))
		return
	}
	if r.Header.Get("Idempotency-Key") != "" && h.idempotency == nil {
		httpidempotency.Write(w, textResponse(http.StatusServiceUnavailable, "Idempotency service unavailable"))
		return
	}
	coordinator := h.idempotency
	if coordinator == nil {
		coordinator = httpidempotency.NewCoordinator(nil)
	}
	response := coordinator.Do(
		r.Context(), "preauth:register:"+accountID, r.Header.Get("Idempotency-Key"), payloadHash,
		h.retention.Registration,
		func() (string, error) { return h.messageIDs.GenerateMessageID(r.Context()) },
		func(messageID string) (httpidempotency.Response, error) {
			created, callErr := register(h.users, r.Context(), accountID, password, messageID)
			if callErr != nil {
				return httpidempotency.Response{}, callErr
			}
			if !created {
				return textResponse(http.StatusUnauthorized, "Account already exists"), nil
			}
			return httpidempotency.JSONResponse(http.StatusOK, serverresponse.RegisterResponse{Success: true}), nil
		},
		func(err error) httpidempotency.Response { return mapUserDataError("register", err) },
	)
	writeResult(w, response)
}

func writeResult(w http.ResponseWriter, response httpidempotency.Response) {
	if response.Status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "1")
		w.Header().Set("Cache-Control", "no-store")
	}
	httpidempotency.Write(w, response)
}

func mapUserDataError(operation string, err error) httpidempotency.Response {
	if internalerrors.IsRequestTimeout(err) {
		return textResponse(http.StatusServiceUnavailable, "Request timed out")
	}
	if errors.Is(err, internalerrors.ErrUserDataUnavailable) {
		return textResponse(http.StatusServiceUnavailable, "UserData service unavailable")
	}
	if errors.Is(err, internalerrors.ErrRedisUnavailable) {
		return textResponse(http.StatusServiceUnavailable, "Redis service unavailable")
	}
	if operation == "register" {
		return textResponse(http.StatusInternalServerError, "Error occurred while registering")
	}
	return textResponse(http.StatusInternalServerError, "Error occurred while logging in")
}

func textResponse(status int, body string) httpidempotency.Response {
	return httpidempotency.Response{Status: status, ContentType: "text/plain; charset=utf-8", Body: []byte(fmt.Sprintf("%s\n", body))}
}
