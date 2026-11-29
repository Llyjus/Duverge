package middleware

import (
	"context"
	"net/http"
	"time"
)

// Timeout adds a request-scoped deadline when timeout is positive. Cancellation
// is cooperative: handlers and downstream calls must observe the request context.
func Timeout(timeout time.Duration, next http.Handler) http.Handler {
	if timeout <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
