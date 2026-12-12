package auth

type AuthMessage struct {
	Type        string `json:"type"`
	AccessToken string `json:"token"`
}
