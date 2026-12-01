package login

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	internalerrors "gateway/internal/errors"
	"gateway/internal/metrics"
	"gateway/internal/service/html/port"
	serverresponse "gateway/internal/service/html/serverResponse"
	"gateway/internal/service/httpidempotency"
	gen "gateway/proto/userdata/gen"
	"net/http"
	"time"
)

type UserDataService interface {
	UserLogin(context.Context, *gen.UserLoginRequest) (*gen.UserLoginResponse, error)
	UserRegistration(context.Context, *gen.UserRegistrationRequest) (*gen.UserRegistrationResponse, error)
}

type Handler struct {
	users    UserDataService
	sessions interface {
		port.MessageIDGenerator
		port.SessionCreator
	}
	idempotency *httpidempotency.Coordinator
	retention   httpidempotency.Retention
}

func NewHandler(users UserDataService, sessions interface {
	port.MessageIDGenerator
	port.SessionCreator
}) *Handler {
	var coordinator *httpidempotency.Coordinator
	if store, ok := sessions.(httpidempotency.Store); ok {
		coordinator = httpidempotency.NewCoordinator(store)
	}
	return &Handler{
		users:       users,
		sessions:    sessions,
		idempotency: coordinator,
		retention:   httpidempotency.RetentionFromEnv(),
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
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpidempotency.Write(w, textResponse(http.StatusBadRequest, "Invalid request body"))
		return
	}
	if req.Type != "login" && req.Type != "register" {
		httpidempotency.Write(w, textResponse(http.StatusBadRequest, "Invalid request type"))
		return
	}
	operation = req.Type

	payloadHash, err := httpidempotency.PayloadHash(r.Method, r.URL.Path, req.Type, struct {
		AccountID string `json:"accountId"`
		Password  string `json:"password"`
	}{req.Username, req.Password})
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
	retention := h.retention.Login
	if req.Type == "register" {
		retention = h.retention.Registration
	}
	response := coordinator.Do(
		r.Context(),
		"preauth:"+req.Type+":"+req.Username,
		r.Header.Get("Idempotency-Key"),
		payloadHash,
		retention,
		func() (string, error) { return h.sessions.GenerateMessageID(r.Context()) },
		func(messageID string) (httpidempotency.Response, error) {
			if req.Type == "login" {
				sessionID, callErr := login(h.users, r.Context(), req.Username, req.Password, messageID)
				if callErr != nil {
					return httpidempotency.Response{}, callErr
				}
				if sessionID == "" {
					return textResponse(http.StatusUnauthorized, "Invalid username or password"), nil
				}
				return httpidempotency.JSONResponse(http.StatusOK, serverresponse.LoginResponse{
					Success: true, SessionID: sessionID,
				}), nil
			}
			created, callErr := register(h.users, r.Context(), req.Username, req.Password, messageID)
			if callErr != nil {
				return httpidempotency.Response{}, callErr
			}
			if !created {
				return textResponse(http.StatusUnauthorized, "Account already exists"), nil
			}
			return httpidempotency.JSONResponse(http.StatusOK, serverresponse.RegisterResponse{Success: true}), nil
		},
		func(err error) httpidempotency.Response { return mapUserDataError(req.Type, err) },
	)
	if req.Type == "login" && response.Status == http.StatusOK {
		var loginResponse serverresponse.LoginResponse
		if err := json.Unmarshal(response.Body, &loginResponse); err != nil || loginResponse.SessionID == "" {
			response = mapUserDataError("login", fmt.Errorf("%w: cached login response is invalid", internalerrors.ErrRedisUnavailable))
		} else if sessionID, err := h.sessions.CreateSession(r.Context(), loginResponse.SessionID, req.Username); err != nil || sessionID == "" {
			response = mapUserDataError("login", fmt.Errorf("%w: create login session: %v", internalerrors.ErrRedisUnavailable, err))
		}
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
