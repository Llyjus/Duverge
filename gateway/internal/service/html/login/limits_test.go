package login

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestSharedWindows(t *testing.T) {
	db := miniredis.RunT(t)
	now := time.Now()
	db.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	defer client.Close()
	l := rateLimits{client, 3, 20}
	check := func(host, op, user string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = host
		r.Header.Set("X-Forwarded-For", user)
		w := httptest.NewRecorder()
		if l.admit(w, r, op, user) != (want == 200) || w.Code != want {
			t.Fatalf("%d want %d: %s", w.Code, want, w.Body.String())
		}
		if want == 429 && w.Header().Get("Retry-After") == "" {
			t.Fatal("missing retry")
		}
	}
	for i := 0; i < 4; i++ {
		want := 200
		if i == 3 {
			want = 429
		}
		check(fmt.Sprintf("192.0.2.1:%d", 1000+i), "login", fmt.Sprint(i), want)
	}
	for i := 0; i < 5; i++ {
		check(fmt.Sprintf("192.0.2.%d:80", i+1), "register", "Alice", 200)
	}
	check("192.0.2.9:80", "register", " ALICE ", 429)
	db.SetTime(now.Add(time.Minute))
	check("192.0.2.9:80", "register", "alice", 200)
	check("192.0.2.1:80", "login", "1", 200)
}

func TestConcurrentAdmission(t *testing.T) {
	db := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	defer client.Close()
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Go(func() {
			l := rateLimits{client, 120, 30}
			r := httptest.NewRequest("POST", "/login", nil)
			w := httptest.NewRecorder()
			if l.admit(w, r, "login", "same") {
				accepted.Add(1)
			} else if w.Code != 429 {
				t.Errorf("status %d", w.Code)
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 10 {
		t.Fatalf("accepted %d", accepted.Load())
	}
}

func TestLimiterUnavailable(t *testing.T) {
	db := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	client.Close()
	limits := rateLimits{client, 120, 30}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/login", nil)
	if limits.admit(w, r, "register", "new") || w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("unavailable limiter: %d %v", w.Code, w.Header())
	}
}

func TestSharedInflightLimit(t *testing.T) {
	t.Setenv("AUTH_MAX_INFLIGHT", "1")
	h := NewHandler(nil, nil, nil)
	h.inflight <- struct{}{}
	for _, op := range []string{"login", "register"} {
		r := httptest.NewRequest("POST", "/login", strings.NewReader(`{"type":"`+op+`","accountId":"u","password":"p"}`))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
			t.Fatalf("%s %d", op, w.Code)
		}
	}
	<-h.inflight
}
