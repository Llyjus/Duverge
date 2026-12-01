package httpidempotency

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	StatusProcessing = "PROCESSING"
	StatusCompleted  = "COMPLETED"
)

type Record struct {
	RedisKey       string        `json:"-"`
	MessageID      string        `json:"messageID"`
	PayloadHash    string        `json:"payloadHash"`
	Status         string        `json:"status"`
	ResponseStatus int           `json:"responseStatus,omitempty"`
	ResponseBody   []byte        `json:"responseBody,omitempty"`
	ContentType    string        `json:"contentType,omitempty"`
	CreatedAt      time.Time     `json:"createdAt"`
	UpdatedAt      time.Time     `json:"updatedAt"`
	Retention      time.Duration `json:"-"`
}

type Store interface {
	Begin(context.Context, string, string, string, time.Duration) (*Record, bool, error)
	Complete(context.Context, *Record, int, string, []byte) (*Record, error)
}

type Response struct {
	Status      int
	ContentType string
	Body        []byte
}

type Execute func(messageID string) (Response, error)
type GenerateMessageID func() (string, error)
type MapError func(error) Response

var ErrPayloadConflict = errors.New("idempotency key was reused with a different request payload")

type Coordinator struct{ store Store }

func NewCoordinator(store Store) *Coordinator { return &Coordinator{store: store} }

func PayloadHash(method, path, operation string, canonicalPayload any) (string, error) {
	body, err := json.Marshal(canonicalPayload)
	if err != nil {
		return "", err
	}
	canonical := method + "\n" + path + "\n" + operation + "\n" + string(body)
	key := os.Getenv("HTTP_IDEMPOTENCY_HMAC_KEY")
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func ValidateKey(key string) bool {
	return key != "" && len(key) <= 200 && strings.TrimSpace(key) == key
}

func (c *Coordinator) Do(
	ctx context.Context,
	scope, key, payloadHash string,
	retention time.Duration,
	generate GenerateMessageID,
	execute Execute,
	mapError MapError,
) Response {
	if key == "" {
		messageID, err := generate()
		if err != nil {
			return mapError(err)
		}
		response, err := execute(messageID)
		if err != nil {
			return mapError(err)
		}
		return response
	}
	if !ValidateKey(key) {
		return textResponse(http.StatusBadRequest, "Invalid Idempotency-Key")
	}

	record, _, err := c.store.Begin(ctx, scope, key, payloadHash, retention)
	if err != nil {
		return textResponse(http.StatusServiceUnavailable, "Idempotency service unavailable")
	}
	if record.PayloadHash != payloadHash {
		return textResponse(http.StatusConflict, ErrPayloadConflict.Error())
	}
	if record.Status == StatusCompleted {
		return Response{
			Status:      record.ResponseStatus,
			ContentType: record.ContentType,
			Body:        record.ResponseBody,
		}
	}

	response, err := execute(record.MessageID)
	if err != nil {
		// Keep PROCESSING for uncertain downstream outcomes. A retry reuses the
		// original MessageID so the service lease or durable result can recover it.
		return mapError(err)
	}
	completed, err := c.store.Complete(ctx, record, response.Status, response.ContentType, response.Body)
	if err != nil {
		return textResponse(http.StatusServiceUnavailable, "Request result could not be persisted; retry with the same Idempotency-Key")
	}
	return Response{
		Status:      completed.ResponseStatus,
		ContentType: completed.ContentType,
		Body:        completed.ResponseBody,
	}
}

func Write(w http.ResponseWriter, response Response) {
	status := response.Status
	if status == 0 {
		status = http.StatusOK
	}
	if response.ContentType != "" {
		w.Header().Set("Content-Type", response.ContentType)
	}
	w.WriteHeader(status)
	_, _ = w.Write(response.Body)
}

func JSONResponse(status int, value any) Response {
	body, err := json.Marshal(value)
	if err != nil {
		return textResponse(http.StatusInternalServerError, "Failed to encode response")
	}
	return Response{Status: status, ContentType: "application/json", Body: append(body, '\n')}
}

func textResponse(status int, body string) Response {
	return Response{Status: status, ContentType: "text/plain; charset=utf-8", Body: []byte(body + "\n")}
}

type Retention struct {
	Login         time.Duration
	Registration  time.Duration
	Authenticated time.Duration
}

func RetentionFromEnv() Retention {
	return Retention{
		Login:         durationEnv("HTTP_IDEMPOTENCY_LOGIN_TTL", 15*time.Minute),
		Registration:  durationEnv("HTTP_IDEMPOTENCY_REGISTER_TTL", 30*24*time.Hour),
		Authenticated: durationEnv("HTTP_IDEMPOTENCY_MUTATION_TTL", 24*time.Hour),
	}
}

func durationEnv(name string, fallback time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return fallback
	}
	return duration
}
