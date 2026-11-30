package message

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	KeyPrefix   = "message_id:"
	LeasePrefix = "message_id_lease:"
	Uncompleted = "uncompleted"
	Processing  = "processing"
	Completed   = "completed"
	TTL         = time.Hour
	LeaseTTL    = 30 * time.Second
)

var ErrNotProcessing = errors.New("message ID is missing or is not processing")

func Key(id string) string {
	return KeyPrefix + id
}

func LeaseKey(messageKey string) string {
	if !strings.HasPrefix(messageKey, KeyPrefix) {
		return ""
	}
	return LeasePrefix + strings.TrimPrefix(messageKey, KeyPrefix)
}

func OwnerTokenFromIDs(messageIDs []string) string {
	if len(messageIDs) < 2 {
		return ""
	}
	return messageIDs[1]
}

func EnsureProcessing(ctx context.Context, tx *redis.Tx, key, ownerToken string) error {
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
	if ownerToken != "" {
		lease, err := tx.Get(ctx, LeaseKey(key)).Result()
		if err != nil {
			return ErrNotProcessing
		}
		token, until, ok := ParseLease(lease)
		redisNow, err := tx.Time(ctx).Result()
		if err != nil {
			return err
		}
		if !ok || token != ownerToken || until <= redisNow.UnixMilli() {
			return ErrNotProcessing
		}
	}
	return nil
}

func ParseLease(value string) (string, int64, bool) {
	token, untilText, ok := strings.Cut(value, "|")
	if !ok || token == "" {
		return "", 0, false
	}
	until, err := strconv.ParseInt(untilText, 10, 64)
	return token, until, err == nil
}

func QueueCompletion(ctx context.Context, pipe redis.Pipeliner, key string) {
	if key != "" {
		pipe.Set(ctx, key, Completed, TTL)
		pipe.Del(ctx, LeaseKey(key))
	}
}
