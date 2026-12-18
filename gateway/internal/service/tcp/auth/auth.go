package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/redis/go-redis/v9"

	authservice "gateway/internal/service/auth"
	connection "gateway/internal/service/tcp/connection"
	protocol "gateway/internal/service/tcp/protocol"
)

type LoginSessionResolver interface {
	GetSession(context.Context, string, string) (authservice.LoginSession, error)
	GetSessionByAccessToken(context.Context, string) (authservice.LoginSession, error)
	HasAccessToken(context.Context, string, string) (bool, error)
}

func Authenticate(
	session *connection.Session,
	manager *connection.ConnectionManager,
	redisClient *redis.Client,
	ctx context.Context,
	data json.RawMessage,
	tokens *authservice.JWTService,
	sessionResolvers ...LoginSessionResolver,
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
	var loginSession authservice.LoginSession
	if authMsg.LoginSessionID != "" {
		if len(sessionResolvers) == 0 || sessionResolvers[0] == nil {
			return fmt.Errorf("%w: login session verification is unavailable", protocol.ErrAuthenticationFailed)
		}
		loginSession, err = sessionResolvers[0].GetSession(ctx, authMsg.LoginSessionID, userID)
		if err != nil {
			return fmt.Errorf("%w: login session is invalid", protocol.ErrAuthenticationFailed)
		}
		bound, bindErr := sessionResolvers[0].HasAccessToken(ctx, loginSession.SessionID, claims.ID)
		if bindErr != nil || !bound {
			return fmt.Errorf("%w: access token is not associated with the login session", protocol.ErrAuthenticationFailed)
		}
	} else if len(sessionResolvers) > 0 && sessionResolvers[0] != nil {
		resolved, resolveErr := sessionResolvers[0].GetSessionByAccessToken(ctx, claims.ID)
		if resolveErr == nil {
			loginSession = resolved
		} else if errors.Is(resolveErr, authservice.ErrLoginSessionInactive) {
			return fmt.Errorf("%w: login session is inactive", protocol.ErrAuthenticationFailed)
		} else if !errors.Is(resolveErr, authservice.ErrRefreshTokenInvalid) {
			// Access Token validation remains stateless. If the optional session
			// index is unavailable, authenticate the JWT without session metadata;
			// session-scoped logout cannot target this connection until it reconnects.
		}
	}

	// Create user status in Redis
	if manager.Claim == nil {
		if err := authservice.UserStatusCreation(
			redisClient,
			ctx,
			userID,
		); err != nil {
			// Online status is a Redis-backed business side effect, not an identity
			// credential. A valid JWT still authenticates when Redis is unavailable.
			log.Printf("[TCP] could not initialize online status after JWT authentication: %v", err)
		}

	}
	// Bind the verified JWT identity and register the authenticated connection.
	session.UserID = userID
	session.SessionID = loginSession.SessionID
	session.DeviceID = loginSession.DeviceID
	session.JWTID = claims.ID
	if err := manager.Register(ctx, session); err != nil {
		return fmt.Errorf("%w: presence registration failed: %v", protocol.ErrInternal, err)
	}

	return nil
}
