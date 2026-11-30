package redisstore

import (
	"context"
	"fmt"

	internalerrors "gateway/internal/errors"
	"gateway/internal/function"
	"gateway/internal/service/auth"
	"gateway/internal/service/html/port"

	"github.com/redis/go-redis/v9"
)

// HTTPStore adapts Redis-backed session and message ID operations for HTTP handlers.
type HTTPStore struct{ client *redis.Client }

var (
	_ port.MessageIDGenerator   = (*HTTPStore)(nil)
	_ port.SessionCreator       = (*HTTPStore)(nil)
	_ port.SessionAuthenticator = (*HTTPStore)(nil)
	_ port.UserIDLookup         = (*HTTPStore)(nil)
)

func NewHTTPStore(client *redis.Client) *HTTPStore { return &HTTPStore{client: client} }

func (s *HTTPStore) GenerateMessageID(ctx context.Context) (string, error) {
	return function.GenerateMessageID(ctx, s.client)
}

func (s *HTTPStore) CreateSession(ctx context.Context, sessionID, accountID string) (string, error) {
	createdID, err := auth.SessionCreation(ctx, s.client, sessionID, accountID)
	if err != nil {
		return "", fmt.Errorf("%w: create session: %w", internalerrors.ErrRedisUnavailable, err)
	}
	return createdID, nil
}

func (s *HTTPStore) AuthenticateSession(ctx context.Context, sessionID string) (string, error) {
	return auth.SessionAuthentication(ctx, s.client, sessionID)
}

func (s *HTTPStore) GetUserIDFromSessionID(ctx context.Context, sessionID string) (string, error) {
	return auth.GetUserIDFromSessionID(s.client, ctx, sessionID)
}
