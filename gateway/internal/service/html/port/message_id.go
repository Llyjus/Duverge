package port

import "context"

// MessageIDGenerator reserves request IDs for downstream idempotent operations.
type MessageIDGenerator interface {
	GenerateMessageID(ctx context.Context) (string, error)
}
