package service

import (
	"context"
	"errors"
	"strings"

	"room/internal/message"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	messageClaimed = "claimed"
)

var (
	ErrMessageIDAlreadyCompleted  = errors.New("message ID is already completed")
	ErrMessageIDAlreadyProcessing = errors.New("message ID is already processing")
	ErrMessageIDNotUncompleted    = errors.New("message ID is missing or is not uncompleted")
	ErrMessageIDNotCompleted      = errors.New("message ID operation did not commit completion")
)

// IdempotencyService atomically claims shared Gateway/Room message state before
// running an operation, which must commit its Redis changes and completed state together.
type IdempotencyService struct {
	store MessageStateStore
}

// MessageStateStore is the Redis-backed state contract used by the service.
type MessageStateStore interface {
	Claim(ctx context.Context, key string) (string, error)
	Release(ctx context.Context, key string) (bool, error)
	Get(ctx context.Context, key string) (string, error)
}

type redisMessageStateStore struct{ client *redis.Client }

var claimMessageScript = redis.NewScript(`
local state = redis.call('GET', KEYS[1])
if state == ARGV[1] then
    redis.call('SET', KEYS[1], ARGV[2], 'KEEPTTL')
    return 'claimed'
end
return state or ''
`)

var releaseMessageScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return 0
end
redis.call('SET', KEYS[1], ARGV[2], 'KEEPTTL')
return 1
`)

func (s redisMessageStateStore) Claim(ctx context.Context, key string) (string, error) {
	result, err := claimMessageScript.Run(ctx, s.client, []string{key}, message.Uncompleted, message.Processing).Text()
	return result, err
}

func (s redisMessageStateStore) Get(ctx context.Context, key string) (string, error) {
	return s.client.Get(ctx, key).Result()
}

func (s redisMessageStateStore) Release(ctx context.Context, key string) (bool, error) {
	result, err := releaseMessageScript.Run(
		ctx,
		s.client,
		[]string{key},
		message.Processing,
		message.Uncompleted,
	).Int()
	return result == 1, err
}

func NewIdempotencyService(client *redis.Client) *IdempotencyService {
	return &IdempotencyService{store: redisMessageStateStore{client: client}}
}

func NewIdempotencyServiceWithStore(store MessageStateStore) *IdempotencyService {
	return &IdempotencyService{store: store}
}

func (s *IdempotencyService) Run(ctx context.Context, messageID string, operation func(string) error) error {
	if strings.TrimSpace(messageID) == "" {
		return status.Error(codes.FailedPrecondition, "message_id is required")
	}

	key := message.Key(messageID)
	state, err := s.store.Claim(ctx, key)
	if err != nil {
		return status.Errorf(codes.Unavailable, "claim message ID in Redis: %v", err)
	}
	switch state {
	case messageClaimed:
	case message.Completed:
		return status.Error(codes.AlreadyExists, ErrMessageIDAlreadyCompleted.Error())
	case message.Processing:
		return status.Error(codes.Aborted, ErrMessageIDAlreadyProcessing.Error())
	case "":
		return status.Error(codes.FailedPrecondition, ErrMessageIDNotUncompleted.Error())
	default:
		return status.Error(codes.FailedPrecondition, ErrMessageIDNotUncompleted.Error())
	}
	if err := operation(messageID); err != nil {
		released, releaseErr := s.store.Release(ctx, key)
		if releaseErr != nil {
			return status.Errorf(codes.Unavailable, "operation failed: %v; release message ID claim: %v", err, releaseErr)
		}
		if !released {
			return status.Errorf(codes.Unavailable, "operation failed: %v; message ID claim was not released", err)
		}
		return err
	}
	state, err = s.store.Get(ctx, key)
	if err != nil {
		return status.Errorf(codes.Unavailable, "verify message ID completion in Redis: %v", err)
	}
	if state != message.Completed {
		return status.Error(codes.Unavailable, ErrMessageIDNotCompleted.Error())
	}
	return nil
}
