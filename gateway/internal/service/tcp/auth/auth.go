package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/redis/go-redis/v9"

	authservice "gateway/internal/service/auth"
	connection "gateway/internal/service/tcp/connection"
	protocol "gateway/internal/service/tcp/protocol"
)

func Authenticate(
	session *connection.Session,
	manager *connection.ConnectionManager,
	redisClient *redis.Client,
	ctx context.Context,
	data json.RawMessage,
	tokens *authservice.JWTService,
) error {
	// Decode authentication data
	var authMsg AuthMessage
	if err := json.Unmarshal(data, &authMsg); err != nil {
		return fmt.Errorf("%w: %v", protocol.ErrInvalidMessage, err)
	}

	// Check login session
	if authMsg.AccessToken == "" {
		return fmt.Errorf("%w: missing access token", protocol.ErrInvalidMessage)
	}

	if tokens == nil {
		return fmt.Errorf("%w: JWT authentication is not configured", protocol.ErrInternal)
	}
	claims, err := tokens.Validate(authMsg.AccessToken)
	if err != nil {
		return fmt.Errorf("%w: %v", protocol.ErrAuthenticationFailed, err)
	}
	userID := claims.Subject

	if userID == "" {
		return fmt.Errorf("%w: empty user ID", protocol.ErrAuthenticationFailed)
	}

	// Create user status in Redis
	if err := authservice.UserStatusCreation(
		redisClient,
		ctx,
		userID,
	); err != nil {
		// Online status is a Redis-backed business side effect, not an identity
		// credential. A valid JWT still authenticates when Redis is unavailable.
		log.Printf("[TCP] could not initialize online status after JWT authentication: %v", err)
	}

	// Bind the verified JWT identity and register the authenticated connection.
	session.UserID = userID
	// Keep only the non-secret JWT ID for disconnect notifications.
	session.SessionID = claims.ID
	session.AuthStatus = true
	manager.Add(session)

	return nil
}
