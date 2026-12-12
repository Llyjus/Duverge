package sessionLogin

import (
	"encoding/json"
	"gateway/internal/middleware"
	serverresponse "gateway/internal/service/html/serverResponse"
	"net/http"
)

// Handler retains the old route as a token validation endpoint. Authentication
// is performed by the shared JWT middleware before this handler is called.
type Handler struct{}

func NewHandler() *Handler { return &Handler{} }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && r.Body != http.NoBody {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if _, ok := middleware.UserIDFromContext(r.Context()); !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(serverresponse.SessionLoginResponse{Success: true})
}
