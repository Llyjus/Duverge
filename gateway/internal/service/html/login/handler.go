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
	"net/http"
	"time"

	gen "gateway/proto/userdata/gen"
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
}

func NewHandler(users UserDataService, sessions interface {
	port.MessageIDGenerator
	port.SessionCreator
}) *Handler {
	return &Handler{users: users, sessions: sessions}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {

	// Start measuring the duration of the request
	started := time.Now()
	operation := "unknown"
	defer func() {
		if operation != "unknown" {
			metrics.RequestDuration.WithLabelValues("gateway", operation, "http_total").Observe(time.Since(started).Seconds())
		}
	}()

	fmt.Println("Received login request")

	// Decode the request body into a struct
	var req struct {
		Type     string `json:"type"`
		Username string `json:"accountId"`
		Password string `json:"password"`
	}
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if req.Type == "login" || req.Type == "register" {
		operation = req.Type
	}
	switch req.Type {

	case "login":
		var res string
		res, err = login(h.users, h.sessions, r.Context(), req.Username, req.Password)

		if err != nil {
			if internalerrors.IsRequestTimeout(err) {
				http.Error(w, "Request timed out", http.StatusServiceUnavailable)
				return
			}
			if errors.Is(err, internalerrors.ErrUserDataUnavailable) {
				http.Error(w, "UserData service unavailable", http.StatusServiceUnavailable)
				return
			}
			if errors.Is(err, internalerrors.ErrRedisUnavailable) {
				http.Error(w, "Redis service unavailable", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "Error occurred while logging in", http.StatusInternalServerError)
			return
		}

		switch res {
		case "":
			http.Error(w, "Invalid username or password", http.StatusUnauthorized)
		default:

			response := serverresponse.LoginResponse{
				Success:   true,
				SessionID: res,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		}

	case "register":
		var res bool
		res, err = register(h.users, h.sessions, r.Context(), req.Username, req.Password)

		if err != nil {
			if internalerrors.IsRequestTimeout(err) {
				http.Error(w, "Request timed out", http.StatusServiceUnavailable)
				return
			}
			if errors.Is(err, internalerrors.ErrUserDataUnavailable) {
				http.Error(w, "UserData service unavailable", http.StatusServiceUnavailable)
				return
			}
			if errors.Is(err, internalerrors.ErrRedisUnavailable) {
				http.Error(w, "Redis service unavailable", http.StatusServiceUnavailable)
				return
			}
			http.Error(
				w,
				"Error occurred while registering",
				http.StatusInternalServerError)
			return
		}

		switch res {
		case true:
			response := serverresponse.RegisterResponse{
				Success: true,
			}

			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
		case false:
			http.Error(w, "Account already exists", http.StatusUnauthorized)
		}

	default:
		http.Error(w, "Invalid request type", http.StatusBadRequest)
	}
}
