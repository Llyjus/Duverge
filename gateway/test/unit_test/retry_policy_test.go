package unittest

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"gateway/internal/client/retry"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestPolicyFromEnv(t *testing.T) {
	t.Run("defaults when unset", func(t *testing.T) {
		t.Setenv("GATEWAY_GRPC_RETRY_MAX_ATTEMPTS", "")
		t.Setenv("GATEWAY_GRPC_RETRY_INTERVAL", "")

		got, err := retry.PolicyFromEnv()
		if err != nil {
			t.Fatalf("PolicyFromEnv() error = %v", err)
		}
		if want := retry.DefaultPolicy(); got != want {
			t.Fatalf("PolicyFromEnv() = %+v, want %+v", got, want)
		}
	})

	t.Run("accepts minimum positive values", func(t *testing.T) {
		t.Setenv("GATEWAY_GRPC_RETRY_MAX_ATTEMPTS", "1")
		t.Setenv("GATEWAY_GRPC_RETRY_INTERVAL", "1ns")

		got, err := retry.PolicyFromEnv()
		if err != nil {
			t.Fatalf("PolicyFromEnv() error = %v", err)
		}
		if want := (retry.Policy{MaxAttempts: 1, Interval: time.Nanosecond}); got != want {
			t.Fatalf("PolicyFromEnv() = %+v, want %+v", got, want)
		}
	})

	for _, test := range []struct {
		name     string
		variable string
		value    string
	}{
		{name: "attempts not a number", variable: "GATEWAY_GRPC_RETRY_MAX_ATTEMPTS", value: "many"},
		{name: "attempts zero", variable: "GATEWAY_GRPC_RETRY_MAX_ATTEMPTS", value: "0"},
		{name: "attempts negative", variable: "GATEWAY_GRPC_RETRY_MAX_ATTEMPTS", value: "-1"},
		{name: "interval malformed", variable: "GATEWAY_GRPC_RETRY_INTERVAL", value: "soon"},
		{name: "interval zero", variable: "GATEWAY_GRPC_RETRY_INTERVAL", value: "0s"},
		{name: "interval negative", variable: "GATEWAY_GRPC_RETRY_INTERVAL", value: "-1ms"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GATEWAY_GRPC_RETRY_MAX_ATTEMPTS", "")
			t.Setenv("GATEWAY_GRPC_RETRY_INTERVAL", "")
			t.Setenv(test.variable, test.value)

			if _, err := retry.PolicyFromEnv(); err == nil {
				t.Fatal("PolicyFromEnv() error = nil, want invalid configuration error")
			}
		})
	}
}

func TestDoRetriesUnavailableUntilSuccess(t *testing.T) {
	var attempts atomic.Int32
	result, err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 3, Interval: time.Millisecond}, func(context.Context) (string, error) {
		if attempts.Add(1) < 3 {
			return "", status.Error(codes.Unavailable, "temporary")
		}
		return "ok", nil
	})
	if err != nil || result != "ok" {
		t.Fatalf("Do() = (%q, %v), want (ok, nil)", result, err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func TestDoDoesNotRetryPermanentStatusCodes(t *testing.T) {
	var attempts atomic.Int32
	_, err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 3, Interval: time.Millisecond}, func(context.Context) (string, error) {
		attempts.Add(1)
		return "", status.Error(codes.PermissionDenied, "permanent")
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("error = %v, want PermissionDenied", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1", got)
	}
}

func TestDoHonorsSingleAttemptBoundary(t *testing.T) {
	wantErr := status.Error(codes.Unavailable, "still unavailable")
	var attempts atomic.Int32

	_, err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 1, Interval: time.Millisecond}, func(context.Context) (string, error) {
		attempts.Add(1)
		return "", wantErr
	})
	if err != wantErr {
		t.Fatalf("Do() error = %v, want original error %v", err, wantErr)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1", got)
	}
}

func TestDoReturnsFinalUnavailableErrorAfterAttemptLimit(t *testing.T) {
	wantErr := status.Error(codes.Unavailable, "still unavailable")
	var attempts atomic.Int32

	_, err := retry.Do(context.Background(), retry.Policy{MaxAttempts: 3, Interval: time.Millisecond}, func(context.Context) (string, error) {
		attempts.Add(1)
		return "", wantErr
	})
	if err != wantErr {
		t.Fatalf("Do() error = %v, want final error %v", err, wantErr)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func TestDoRejectsInvalidPolicyBeforeCalling(t *testing.T) {
	for _, policy := range []retry.Policy{
		{MaxAttempts: 0, Interval: time.Millisecond},
		{MaxAttempts: 1, Interval: 0},
		{MaxAttempts: 1, Interval: -time.Millisecond},
	} {
		t.Run(fmt.Sprintf("attempts-%d-interval-%s", policy.MaxAttempts, policy.Interval), func(t *testing.T) {
			var called bool
			_, err := retry.Do(context.Background(), policy, func(context.Context) (string, error) {
				called = true
				return "unexpected", nil
			})
			if err == nil {
				t.Fatal("Do() error = nil, want invalid policy error")
			}
			if called {
				t.Fatal("call invoked with invalid retry policy")
			}
		})
	}
}

func TestDoStopsWaitingWhenContextExpires(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var attempts atomic.Int32
	started := time.Now()
	_, err := retry.Do(ctx, retry.Policy{MaxAttempts: 3, Interval: time.Second}, func(context.Context) (string, error) {
		attempts.Add(1)
		return "", status.Error(codes.Unavailable, "temporary")
	})
	if err != context.DeadlineExceeded {
		t.Fatalf("error = %v, want context deadline exceeded", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("attempts = %d, want 1", got)
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("retry wait ignored context deadline: %v", elapsed)
	}
}
