package serverresponse

import "time"

type LoginResponse struct {
	Success        bool      `json:"success"`
	AccessToken    string    `json:"accessToken"`
	RefreshToken   string    `json:"refreshToken,omitempty"`
	SessionID      string    `json:"sessionId,omitempty"`
	LoginSessionID string    `json:"loginSessionId,omitempty"`
	TokenType      string    `json:"tokenType"`
	ExpiresAt      time.Time `json:"expiresAt"`
	ExpiresIn      int64     `json:"expiresIn"`
}

type RegisterResponse struct {
	Success bool `json:"success"`
}

type SessionLoginResponse struct {
	Success bool `json:"success"`
}
