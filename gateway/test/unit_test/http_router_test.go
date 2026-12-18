package unittest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gateway/internal/router"
)

func TestRegisterRouteTimeoutPolicy(t *testing.T) {
	t.Run("configured timeout adds deadline", func(t *testing.T) {
		mux := http.NewServeMux()
		router.RegisterRoute(mux, "/with-timeout", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("request context has no deadline")
			}
			w.WriteHeader(http.StatusNoContent)
		}), router.RoutePolicy{Timeout: time.Second})
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/with-timeout", nil))
	})

	for _, timeout := range []time.Duration{0, -time.Second} {
		t.Run("no timeout", func(t *testing.T) {
			mux := http.NewServeMux()
			router.RegisterRoute(mux, "/without-timeout", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, ok := r.Context().Deadline(); ok {
					t.Error("middleware added a deadline for a non-positive timeout")
				}
				w.WriteHeader(http.StatusNoContent)
			}), router.RoutePolicy{Timeout: timeout})
			mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/without-timeout", nil))
		})
	}
}

func TestTimeoutMiddlewarePropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mux := http.NewServeMux()
	observed := make(chan struct{})
	router.RegisterRoute(mux, "/cancel", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(observed)
	}), router.RoutePolicy{Timeout: time.Hour})

	request := httptest.NewRequest(http.MethodGet, "/cancel", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		mux.ServeHTTP(httptest.NewRecorder(), request)
		close(done)
	}()
	cancel()
	select {
	case <-observed:
	case <-time.After(time.Second):
		t.Fatal("handler did not observe request cancellation")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after cancellation")
	}
}

func TestNewHTTPRouterKeepsRoutesRegistered(t *testing.T) {
	handler := router.NewHTTPRouter(nil, nil, nil, time.Second, nil, nil, nil)
	for _, path := range []string{"/login", "/health", "/auth/refresh", "/auth/logout", "/login_session", "/room/user", "/room/userPreparation", "/room/room"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, nil))
		if recorder.Code == http.StatusNotFound {
			t.Errorf("route %q was not registered", path)
		}
	}
}

func TestLegacyEndGameRouteRemoved(t *testing.T) {
	h := router.NewHTTPRouter(nil, nil, nil, time.Second, nil, nil, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/room/endGame", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("legacy endGame returned %d", w.Code)
	}
}
