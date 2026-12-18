package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"room/internal/message"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const messageClaimed = "claimed"

var (
	ErrMessageIDAlreadyCompleted  = errors.New("message ID is already completed")
	ErrMessageIDAlreadyProcessing = errors.New("message ID is already processing")
	ErrMessageIDNotUncompleted    = errors.New("message ID is missing or is not uncompleted")
	ErrMessageIDNotCompleted      = errors.New("message ID operation did not commit completion")
)

// IdempotencyService atomically claims shared Gateway/Room message state before
// running an operation, which commits Redis changes and completion together.
type IdempotencyService struct {
	store MessageStateStore
}

// MessageStateStore is the Redis-backed state contract used by the service.
type MessageStateStore interface {
	Claim(ctx context.Context, key string) (string, string, error)
	Release(ctx context.Context, key, ownerToken string) (bool, error)
	Get(ctx context.Context, key string) (string, error)
	GetResult(ctx context.Context, key string) (string, error)
}

type redisMessageStateStore struct{ client *redis.Client }

func (s redisMessageStateStore) Claim(ctx context.Context, key string) (string, string, error) {
	leaseKey := message.LeaseKey(key)
	ownerToken, err := randomLeaseToken()
	if err != nil {
		return "", "", err
	}
	var state string
	claimed := false
	resultKey := message.ResultKey(key)
	for attempt := 0; attempt < 5; attempt++ {
		err = s.client.Watch(ctx, func(tx *redis.Tx) error {
			claimed = false
			if _, resultErr := tx.Get(ctx, resultKey).Result(); resultErr == nil {
				state = message.Completed
				return nil
			} else if resultErr != redis.Nil {
				return resultErr
			}
			stateValue, getErr := tx.Get(ctx, key).Result()
			if getErr != nil && getErr != redis.Nil {
				return getErr
			}
			state = stateValue
			if state != message.Uncompleted && state != message.Processing {
				return nil
			}
			redisNow, timeErr := tx.Time(ctx).Result()
			if timeErr != nil {
				return timeErr
			}
			nowMillis := redisNow.UnixMilli()

			leaseValue, leaseErr := tx.Get(ctx, leaseKey).Result()
			if leaseErr != nil && leaseErr != redis.Nil {
				return leaseErr
			}
			if state == message.Processing && leaseErr == nil {
				_, leaseUntil, valid := message.ParseLease(leaseValue)
				if valid && leaseUntil > nowMillis {
					return nil
				}
			}

			reservationTTL, ttlErr := tx.PTTL(ctx, key).Result()
			if ttlErr != nil {
				return ttlErr
			}
			leaseUntil := nowMillis + message.LeaseTTL.Milliseconds()
			lease := ownerToken + "|" + fmt.Sprint(leaseUntil)
			_, txErr := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Set(ctx, key, message.Processing, redis.KeepTTL)
				leaseTTL := time.Duration(0)
				if reservationTTL > 0 {
					leaseTTL = reservationTTL
				}
				if state == message.Processing && leaseErr == nil {
					pipe.Set(ctx, leaseKey, lease, redis.KeepTTL)
				} else {
					pipe.Set(ctx, leaseKey, lease, leaseTTL)
				}
				return nil
			})
			if txErr == nil {
				claimed = true
				state = messageClaimed
			}
			return txErr
		}, key, leaseKey)
		if !errors.Is(err, redis.TxFailedErr) {
			break
		}
	}
	if err != nil {
		return "", "", err
	}
	if claimed {
		return messageClaimed, ownerToken, nil
	}
	return state, "", nil
}

func (s redisMessageStateStore) Get(ctx context.Context, key string) (string, error) {
	return s.client.Get(ctx, key).Result()
}

func (s redisMessageStateStore) GetResult(ctx context.Context, key string) (string, error) {
	return s.client.Get(ctx, message.ResultKey(key)).Result()
}

func (s redisMessageStateStore) Release(ctx context.Context, key, ownerToken string) (bool, error) {
	leaseKey := message.LeaseKey(key)
	released := false
	err := s.client.Watch(ctx, func(tx *redis.Tx) error {
		state, err := tx.Get(ctx, key).Result()
		if err != nil {
			return err
		}
		lease, err := tx.Get(ctx, leaseKey).Result()
		if err != nil {
			return err
		}
		token, _, valid := message.ParseLease(lease)
		if state != message.Processing || !valid || token != ownerToken {
			return nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, key, message.Uncompleted, redis.KeepTTL)
			pipe.Del(ctx, leaseKey)
			return nil
		})
		released = err == nil
		return err
	}, key, leaseKey)
	if errors.Is(err, redis.TxFailedErr) {
		return false, nil
	}
	return released, err
}

func randomLeaseToken() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func NewIdempotencyService(client *redis.Client) *IdempotencyService {
	return &IdempotencyService{store: redisMessageStateStore{client: client}}
}

func NewIdempotencyServiceWithStore(store MessageStateStore) *IdempotencyService {
	return &IdempotencyService{store: store}
}

func (s *IdempotencyService) Run(ctx context.Context, messageID string, operation func(string, string) error) ([]byte, error) {
	if strings.TrimSpace(messageID) == "" {
		return nil, status.Error(codes.FailedPrecondition, "message_id is required")
	}

	key := message.Key(messageID)
	state, ownerToken, err := s.store.Claim(ctx, key)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "claim message ID in Redis: %v", err)
	}
	switch state {
	case messageClaimed:
	case message.Completed:
		result, resultErr := s.store.GetResult(ctx, key)
		if resultErr != nil {
			return nil, status.Errorf(codes.Unavailable, "load completed message result: %v", resultErr)
		}
		return []byte(result), nil
	case message.Processing:
		return nil, status.Error(codes.Aborted, ErrMessageIDAlreadyProcessing.Error())
	case "":
		return nil, status.Error(codes.FailedPrecondition, ErrMessageIDNotUncompleted.Error())
	default:
		return nil, status.Error(codes.FailedPrecondition, ErrMessageIDNotUncompleted.Error())
	}
	if err := operation(messageID, ownerToken); err != nil {
		released, releaseErr := s.store.Release(ctx, key, ownerToken)
		if releaseErr != nil {
			return nil, status.Errorf(codes.Unavailable, "operation failed: %v; release message ID claim: %v", err, releaseErr)
		}
		if !released {
			return nil, status.Errorf(codes.Unavailable, "operation failed: %v; message ID claim was not released", err)
		}
		return nil, err
	}
	state, err = s.store.Get(ctx, key)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "verify message ID completion in Redis: %v", err)
	}
	if state != message.Completed {
		return nil, status.Error(codes.Unavailable, ErrMessageIDNotCompleted.Error())
	}
	result, err := s.store.GetResult(ctx, key)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "load completed message result: %v", err)
	}
	return []byte(result), nil
}
