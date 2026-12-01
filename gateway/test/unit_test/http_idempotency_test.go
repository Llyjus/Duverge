package unittest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"time"

	"gateway/internal/service/httpidempotency"
)

func TestIdempotencyPayloadHashIsStableAndKeyed(t *testing.T) {
	t.Setenv("HTTP_IDEMPOTENCY_HMAC_KEY", "shared-test-secret")
	payload := struct {
		AccountID string `json:"accountId"`
		Password  string `json:"password"`
	}{"alice", "secret"}
	first, err := httpidempotency.PayloadHash("POST", "/login", "login", payload)
	if err != nil {
		t.Fatal(err)
	}
	second, err := httpidempotency.PayloadHash("POST", "/login", "login", payload)
	if err != nil || second != first {
		t.Fatalf("same request hash = %q, %v; want %q", second, err, first)
	}
	changedPayload, err := httpidempotency.PayloadHash("POST", "/login", "login", struct {
		AccountID string `json:"accountId"`
		Password  string `json:"password"`
	}{"alice", "other-secret"})
	if err != nil || changedPayload == first {
		t.Fatalf("changed payload hash = %q, %v; want a different hash", changedPayload, err)
	}
	t.Setenv("HTTP_IDEMPOTENCY_HMAC_KEY", "rotated-test-secret")
	rotated, err := httpidempotency.PayloadHash("POST", "/login", "login", payload)
	if err != nil || rotated == first {
		t.Fatalf("hash after secret change = %q, %v; want a different HMAC", rotated, err)
	}
}

func TestIdempotencyKeyValidation(t *testing.T) {
	for _, key := range []string{"k", "key-123"} {
		if !httpidempotency.ValidateKey(key) {
			t.Errorf("ValidateKey(%q) = false, want true", key)
		}
	}
	for _, key := range []string{"", " leading", "trailing ", string(make([]byte, 201))} {
		if httpidempotency.ValidateKey(key) {
			t.Errorf("ValidateKey(%q) = true, want false", key)
		}
	}
}

func TestConcurrentRetriesShareMessageIDAndOnlyRunBusinessWorkOnce(t *testing.T) {
	store := &httpStoreFake{}
	coordinator := httpidempotency.NewCoordinator(store)
	payloadHash, _ := httpidempotency.PayloadHash("POST", "/room/user", "createRoom", struct{}{})
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	var mu sync.Mutex
	var messageID string
	var businessCalls, downstreamCalls int
	var roomID string
	call := func(id string) (httpidempotency.Response, error) {
		mu.Lock()
		downstreamCalls++
		if id != "" && messageID != "" && id != messageID {
			mu.Unlock()
			return httpidempotency.Response{}, errors.New("duplicate generated MessageID")
		}
		messageID = id
		if businessCalls == 0 {
			businessCalls++
			mu.Unlock()
			close(started)
			<-release
			mu.Lock()
			roomID = "original-room"
			close(finished)
			result := roomID
			mu.Unlock()
			return httpidempotency.JSONResponse(http.StatusOK, map[string]string{"roomId": result}), nil
		} else {
			mu.Unlock()
			<-finished
			mu.Lock()
		}
		result := roomID
		mu.Unlock()
		return httpidempotency.JSONResponse(http.StatusOK, map[string]string{"roomId": result}), nil
	}
	mapError := func(err error) httpidempotency.Response {
		return httpidempotency.Response{Status: http.StatusInternalServerError, Body: []byte(err.Error())}
	}
	firstDone := make(chan httpidempotency.Response, 1)
	go func() {
		firstDone <- coordinator.Do(context.Background(), "user:alice", "shared", payloadHash, time.Hour,
			func() (string, error) { return "unused", nil }, call, mapError)
	}()
	<-started
	secondStarted := make(chan struct{})
	secondDone := make(chan httpidempotency.Response, 1)
	go func() {
		secondDone <- coordinator.Do(context.Background(), "user:alice", "shared", payloadHash, time.Hour,
			func() (string, error) { return "unused", nil }, func(id string) (httpidempotency.Response, error) {
				close(secondStarted)
				return call(id)
			}, mapError)
	}()
	<-secondStarted
	close(release)
	first, second := <-firstDone, <-secondDone
	if first.Status != http.StatusOK || second.Status != first.Status || !strings.EqualFold(string(first.Body), string(second.Body)) {
		t.Fatalf("concurrent responses differ: first=%+v second=%+v", first, second)
	}
	mu.Lock()
	defer mu.Unlock()
	if businessCalls != 1 || downstreamCalls != 2 || messageID != "idem-message" {
		t.Fatalf("business calls=%d downstream calls=%d MessageID=%q; want 1, 2 and reused ID", businessCalls, downstreamCalls, messageID)
	}
}

func TestRetryRecoversDownstreamResultWhenGatewayCannotPersistResponse(t *testing.T) {
	store := &httpStoreFake{completeErr: errors.New("Redis write failed")}
	coordinator := httpidempotency.NewCoordinator(store)
	payloadHash, _ := httpidempotency.PayloadHash("POST", "/room/user", "createRoom", struct{}{})
	var businessCalls int
	call := func(string) (httpidempotency.Response, error) {
		if businessCalls == 0 {
			businessCalls++
		}
		return httpidempotency.JSONResponse(http.StatusOK, map[string]string{"roomId": "persisted-room"}), nil
	}
	mapError := func(err error) httpidempotency.Response {
		return httpidempotency.Response{Status: http.StatusInternalServerError, Body: []byte(err.Error())}
	}
	first := coordinator.Do(context.Background(), "user:alice", "crash-window", payloadHash, time.Hour,
		func() (string, error) { return "unused", nil }, call, mapError)
	if first.Status != http.StatusServiceUnavailable || businessCalls != 1 {
		t.Fatalf("first response=%+v businessCalls=%d; want 503 after one business operation", first, businessCalls)
	}
	store.idemMu.Lock()
	store.completeErr = nil
	store.idemMu.Unlock()
	second := coordinator.Do(context.Background(), "user:alice", "crash-window", payloadHash, time.Hour,
		func() (string, error) { return "unexpected-new-id", nil }, call, mapError)
	if second.Status != http.StatusOK || !strings.Contains(string(second.Body), "persisted-room") || businessCalls != 1 {
		t.Fatalf("recovery response=%+v businessCalls=%d; want stored result without repeating work", second, businessCalls)
	}
}
