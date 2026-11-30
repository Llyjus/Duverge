package port

import "context"

// MessageIDGenerator reserves request IDs for downstream idempotent operations.
type MessageIDGenerator interface {
	GenerateMessageID(ctx context.Context) (string, error)
}

// SessionCreator persists a session returned by UserData.
type SessionCreator interface {
	CreateSession(ctx context.Context, sessionID, accountID string) (string, error)
}

// SessionAuthenticator resolves a session to its account ID.
type SessionAuthenticator interface {
	AuthenticateSession(ctx context.Context, sessionID string) (string, error)
}

// UserIDLookup resolves a session to the Gateway user ID used by Room.
type UserIDLookup interface {
	GetUserIDFromSessionID(ctx context.Context, sessionID string) (string, error)
}
