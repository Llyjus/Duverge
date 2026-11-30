package sessionLogin

import (
	"encoding/json"
	"errors"
	"fmt"
	internalerrors "gateway/internal/errors"
	"gateway/internal/service/html/port"
	serverresponse "gateway/internal/service/html/serverResponse"
	"net/http"
)

type Handler struct{ sessions port.SessionAuthenticator }

func NewHandler(sessions port.SessionAuthenticator) *Handler { return &Handler{sessions: sessions} }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fmt.Println("Received login request by session")

	//decode
	var req struct {
		SessionID string `json:"sessionId"`
	}
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Authenticate the session ID
	accountID, err := h.sessions.AuthenticateSession(r.Context(), req.SessionID)
	if err != nil {
		if errors.Is(err, internalerrors.ErrRedisUnavailable) {
			http.Error(w, "Session service unavailable", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "Unable to authenticate session", http.StatusInternalServerError)
		return
	}

	// Create the response
	var response serverresponse.SessionLoginResponse
	if accountID == "" {
		http.Error(w, "Invalid session ID or session expired", http.StatusUnauthorized)
	} else {
		response = serverresponse.SessionLoginResponse{
			Success: true,
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)

}
