package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	idempotency "room/internal/service"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeMessageStateStore struct {
	mu         sync.Mutex
	state      string
	result     string
	claimErr   error
	releaseErr error
	getErr     error
	setTTL     time.Duration
	ownerToken string
}

func (s *fakeMessageStateStore) Claim(_ context.Context, _ string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimErr != nil {
		return "", "", s.claimErr
	}
	if s.state == "uncompleted" {
		s.state = "processing"
		s.ownerToken = "test-owner"
		return "claimed", s.ownerToken, nil
	}
	return s.state, "", nil
}

func (s *fakeMessageStateStore) Get(context.Context, string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.getErr
}

func (s *fakeMessageStateStore) GetResult(context.Context, string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result, s.getErr
}

func (s *fakeMessageStateStore) commit(expiration time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = "completed"
	s.result = "true"
	s.setTTL = expiration
}

func (s *fakeMessageStateStore) Release(_ context.Context, _, ownerToken string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.releaseErr != nil {
		return false, s.releaseErr
	}
	if s.state != "processing" || s.ownerToken != ownerToken {
		return false, nil
	}
	s.state = "uncompleted"
	return true, nil
}

func (s *fakeMessageStateStore) currentState() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *fakeMessageStateStore) currentTTL() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setTTL
}

func TestIdempotencyServiceRunMarksSuccessfulOperationCompleted(t *testing.T) {
	store := &fakeMessageStateStore{state: "uncompleted"}
	service := idempotency.NewIdempotencyServiceWithStore(store)
	called := false

	_, err := service.Run(context.Background(), "id-1", func(_, _ string) error {
		called = true
		if got := store.currentState(); got != "processing" {
			t.Fatalf("state during operation = %q, want processing", got)
		}
		store.commit(time.Hour)
		return nil
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !called || store.currentState() != "completed" || store.currentTTL() != time.Hour {
		t.Fatalf("operation called=%v, Redis status=%q, TTL=%s; want called, completed and 1h TTL", called, store.currentState(), store.currentTTL())
	}
}

func TestIdempotencyServiceRunReleasesClaimOnOperationError(t *testing.T) {
	store := &fakeMessageStateStore{state: "uncompleted"}
	service := idempotency.NewIdempotencyServiceWithStore(store)
	wantErr := errors.New("operation failed")

	_, err := service.Run(context.Background(), "id-1", func(string, string) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("Run() error = %v, want %v", err, wantErr)
	}
	if got := store.currentState(); got != "uncompleted" {
		t.Fatalf("Redis status = %q, want uncompleted", got)
	}
}

func TestIdempotencyServiceReleasesRedisClaimOnOperationError(t *testing.T) {
	client := newTestRedis(t)
	ctx := context.Background()
	key := "message_id:release-claim"
	if err := client.Set(ctx, key, "uncompleted", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}

	wantErr := errors.New("operation failed")
	_, err := idempotency.NewIdempotencyService(client).Run(ctx, "release-claim", func(string, string) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Run() error = %v, want %v", err, wantErr)
	}
	if state := client.Get(ctx, key).Val(); state != "uncompleted" {
		t.Fatalf("Redis status = %q, want uncompleted", state)
	}
	if ttl := client.TTL(ctx, key).Val(); ttl != time.Hour {
		t.Fatalf("Redis TTL = %s, want original 1h TTL", ttl)
	}
}

func TestIdempotencyServiceRunRejectsConcurrentDuplicate(t *testing.T) {
	client := newTestRedis(t)
	ctx := context.Background()
	if err := client.Set(ctx, "message_id:same-id", "uncompleted", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	service := idempotency.NewIdempotencyService(client)
	operationStarted := make(chan struct{})
	finishOperation := make(chan struct{})
	firstDone := make(chan error, 1)
	var operationCalls atomic.Int32

	go func() {
		_, err := service.Run(ctx, "same-id", func(messageID, _ string) error {
			operationCalls.Add(1)
			close(operationStarted)
			<-finishOperation
			if err := client.Set(ctx, "message_id:"+messageID, "completed", time.Hour).Err(); err != nil {
				return err
			}
			if err := client.Set(ctx, "message_result:"+messageID, "true", time.Hour).Err(); err != nil {
				return err
			}
			return nil
		})
		firstDone <- err
	}()

	<-operationStarted
	_, err := service.Run(ctx, "same-id", func(string, string) error {
		operationCalls.Add(1)
		return nil
	})
	if status.Code(err) != codes.Aborted {
		t.Fatalf("second Run() code = %s, want %s (err=%v)", status.Code(err), codes.Aborted, err)
	}
	if got := operationCalls.Load(); got != 1 {
		t.Fatalf("operation calls = %d, want 1", got)
	}
	if state := client.Get(ctx, "message_id:same-id").Val(); state != "processing" {
		t.Fatalf("Redis state during first operation = %q, want processing", state)
	}

	close(finishOperation)
	if err := <-firstDone; err != nil {
		t.Fatalf("first Run() error = %v", err)
	}
}

func TestIdempotencyServiceRunRejectsInvalidMessageStates(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		state    string
		claimErr error
		wantCode codes.Code
	}{
		{name: "empty ID", id: "", state: "uncompleted", wantCode: codes.FailedPrecondition},
		{name: "missing ID", id: "id-1", wantCode: codes.FailedPrecondition},
		{name: "unknown state", id: "id-1", state: "pending", wantCode: codes.FailedPrecondition},
		{name: "already processing", id: "id-1", state: "processing", wantCode: codes.Aborted},
		{name: "already completed replays result", id: "id-1", state: "completed", wantCode: codes.OK},
		{name: "Redis unavailable", id: "id-1", claimErr: errors.New("Redis unavailable"), wantCode: codes.Unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeMessageStateStore{state: tt.state, claimErr: tt.claimErr}
			if tt.state == "completed" {
				store.result = "original-result"
			}
			called := false
			result, err := idempotency.NewIdempotencyServiceWithStore(store).Run(context.Background(), tt.id, func(string, string) error {
				called = true
				return nil
			})
			if status.Code(err) != tt.wantCode {
				t.Fatalf("status code = %s, want %s (err=%v)", status.Code(err), tt.wantCode, err)
			}
			if called {
				t.Fatal("operation ran for invalid message state")
			}
			if tt.state == "completed" && string(result) != "original-result" {
				t.Fatalf("replayed result = %q, want %q", result, "original-result")
			}
		})
	}
}

func TestIdempotencyServiceRunReturnsRedisCompletionError(t *testing.T) {
	storeErr := errors.New("Redis unavailable")
	store := &fakeMessageStateStore{state: "uncompleted", getErr: storeErr}
	_, err := idempotency.NewIdempotencyServiceWithStore(store).Run(context.Background(), "id-1", func(string, string) error {
		store.commit(time.Hour)
		return nil
	})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("Run() code = %s, want %s (err=%v)", status.Code(err), codes.Unavailable, err)
	}
	if got := store.currentState(); got != "completed" {
		t.Fatalf("Redis status = %q, want completed despite verification read failure", got)
	}
}

func TestIdempotencyServiceRunRequiresOperationToCommitCompletion(t *testing.T) {
	store := &fakeMessageStateStore{state: "uncompleted"}
	_, err := idempotency.NewIdempotencyServiceWithStore(store).Run(context.Background(), "id-1", func(string, string) error {
		return nil
	})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("Run() code = %s, want %s (err=%v)", status.Code(err), codes.Unavailable, err)
	}
	if got := store.currentState(); got != "processing" {
		t.Fatalf("Redis status = %q, want processing when operation failed to commit completion", got)
	}
}

func TestIdempotencyServiceUsesRedisMessageKeyAndCompletionTTL(t *testing.T) {
	client := newTestRedis(t)
	ctx := context.Background()
	if err := client.Set(ctx, "message_id:real-redis", "uncompleted", 0).Err(); err != nil {
		t.Fatal(err)
	}

	called := false
	_, err := idempotency.NewIdempotencyService(client).Run(ctx, "real-redis", func(messageID, ownerToken string) error {
		called = true
		state, err := client.Get(ctx, "message_id:real-redis").Result()
		if err != nil || state != "processing" {
			t.Fatalf("Redis state during operation = %q, %v; want processing", state, err)
		}
		if err := client.Set(ctx, "message_id:"+messageID, "completed", time.Hour).Err(); err != nil {
			return err
		}
		if err := client.Set(ctx, "message_result:"+messageID, "true", time.Hour).Err(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !called {
		t.Fatal("operation was not called")
	}
	state, err := client.Get(ctx, "message_id:real-redis").Result()
	if err != nil || state != "completed" {
		t.Fatalf("Redis state = %q, %v; want completed", state, err)
	}
	if ttl := client.TTL(ctx, "message_id:real-redis").Val(); ttl != time.Hour {
		t.Fatalf("Redis TTL = %s, want 1h", ttl)
	}
}
