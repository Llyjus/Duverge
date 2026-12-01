package redisstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	internalerrors "gateway/internal/errors"
	"gateway/internal/function"
	"gateway/internal/service/auth"
	"gateway/internal/service/html/port"

	"gateway/internal/service/httpidempotency"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const idempotencyCollision = "__message_id_collision__"

var beginIdempotencyScript = redis.NewScript(`
local existing = redis.call('GET', KEYS[1])
if existing then
    return existing
end
local reserved = redis.call('SET', KEYS[2], ARGV[1], 'PX', ARGV[2], 'NX')
if not reserved then
    return '__message_id_collision__'
end
redis.call('SET', KEYS[1], ARGV[3])
return ARGV[3]
`)

var completeIdempotencyScript = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if not current then
    return redis.error_reply('idempotency record is missing')
end
local record = cjson.decode(current)
if record.messageID ~= ARGV[1] or record.payloadHash ~= ARGV[2] then
    return redis.error_reply('idempotency record ownership mismatch')
end
if record.status == 'COMPLETED' then
    return current
end
redis.call('SET', KEYS[1], ARGV[3], 'PX', ARGV[4])
return ARGV[3]
`)

// HTTPStore adapts Redis-backed session and message ID operations for HTTP handlers.
type HTTPStore struct {
	client         *redis.Client
	hmacKeyMissing bool
}

var (
	_ port.MessageIDGenerator   = (*HTTPStore)(nil)
	_ port.SessionCreator       = (*HTTPStore)(nil)
	_ port.SessionAuthenticator = (*HTTPStore)(nil)
	_ port.UserIDLookup         = (*HTTPStore)(nil)
	_ httpidempotency.Store     = (*HTTPStore)(nil)
)

func NewHTTPStore(client *redis.Client) *HTTPStore {
	return &HTTPStore{client: client, hmacKeyMissing: os.Getenv("HTTP_IDEMPOTENCY_HMAC_KEY") == ""}
}

func (s *HTTPStore) GenerateMessageID(ctx context.Context) (string, error) {
	return function.GenerateMessageID(ctx, s.client)
}

func (s *HTTPStore) Begin(
	ctx context.Context,
	scope, idempotencyKey, payloadHash string,
	retention time.Duration,
) (*httpidempotency.Record, bool, error) {
	if s.hmacKeyMissing {
		return nil, false, fmt.Errorf("HTTP_IDEMPOTENCY_HMAC_KEY is required for HTTP idempotency")
	}
	identity := sha256.Sum256([]byte(scope + "\x00" + idempotencyKey))
	redisKey := "idempotency:" + hex.EncodeToString(identity[:])
	for {
		messageID := uuid.NewString()
		candidate := httpidempotency.Record{
			RedisKey:    redisKey,
			MessageID:   messageID,
			PayloadHash: payloadHash,
			Status:      httpidempotency.StatusProcessing,
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
			Retention:   retention,
		}
		encoded, err := json.Marshal(candidate)
		if err != nil {
			return nil, false, err
		}
		result, err := beginIdempotencyScript.Run(
			ctx,
			s.client,
			[]string{redisKey, "message_id:" + messageID},
			"uncompleted",
			function.MessageIDTTL.Milliseconds(),
			string(encoded),
		).Text()
		if err != nil {
			return nil, false, fmt.Errorf("claim HTTP idempotency record: %w", err)
		}
		if result == idempotencyCollision {
			continue
		}
		var record httpidempotency.Record
		if err := json.Unmarshal([]byte(result), &record); err != nil {
			return nil, false, fmt.Errorf("decode HTTP idempotency record: %w", err)
		}
		record.RedisKey = redisKey
		record.Retention = retention
		return &record, record.MessageID == messageID, nil
	}
}

func (s *HTTPStore) Complete(
	ctx context.Context,
	record *httpidempotency.Record,
	responseStatus int,
	contentType string,
	responseBody []byte,
) (*httpidempotency.Record, error) {
	if s.hmacKeyMissing {
		return nil, fmt.Errorf("HTTP_IDEMPOTENCY_HMAC_KEY is required for HTTP idempotency")
	}
	completed := *record
	completed.Status = httpidempotency.StatusCompleted
	completed.ResponseStatus = responseStatus
	completed.ContentType = contentType
	completed.ResponseBody = append([]byte(nil), responseBody...)
	completed.UpdatedAt = time.Now().UTC()
	encoded, err := json.Marshal(completed)
	if err != nil {
		return nil, err
	}
	result, err := completeIdempotencyScript.Run(
		ctx,
		s.client,
		[]string{record.RedisKey},
		record.MessageID,
		record.PayloadHash,
		string(encoded),
		record.Retention.Milliseconds(),
	).Text()
	if err != nil {
		return nil, fmt.Errorf("complete HTTP idempotency record: %w", err)
	}
	var persisted httpidempotency.Record
	if err := json.Unmarshal([]byte(result), &persisted); err != nil {
		return nil, fmt.Errorf("decode completed HTTP idempotency record: %w", err)
	}
	persisted.RedisKey = record.RedisKey
	persisted.Retention = record.Retention
	return &persisted, nil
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
