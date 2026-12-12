package auth

type AuthMessage struct {
	Type           string `json:"type"`
	AccessToken    string `json:"token"`
	LoginSessionID string `json:"loginSessionId,omitempty"`
}
