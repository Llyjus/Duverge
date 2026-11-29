package message

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	KeyPrefix   = "message_id:"
	Uncompleted = "uncompleted"
	Processing  = "processing"
	Completed   = "completed"
	TTL         = time.Hour
)

var ErrNotProcessing = errors.New("message ID is missing or is not processing")

func Key(id string) string {
	return KeyPrefix + id
}

func EnsureProcessing(ctx context.Context, tx *redis.Tx, key string) error {
	if key == "" {
		return nil
	}
	state, err := tx.Get(ctx, key).Result()
	if err != nil {
		return err
	}
	if state != Processing {
		return ErrNotProcessing
	}
	return nil
}

func QueueCompletion(ctx context.Context, pipe redis.Pipeliner, key string) {
	if key != "" {
		pipe.Set(ctx, key, Completed, TTL)
	}
}
