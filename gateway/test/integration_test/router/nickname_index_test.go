package router_test

import (
	"gateway/internal/router"
	"gateway/internal/service/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestNicknameIndexFollowsProfileChanges(t *testing.T) {
	srv := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer db.Close()
	jwt, err := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "test", Audience: "test", TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(nil, db, nil, time.Second, jwt, nil, nil)
	post := func(account, body string, want int) {
		t.Helper()
		token, err := jwt.Issue(account)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/profile/themes", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token.Value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}
	check := func(term, account string, want bool) {
		t.Helper()
		_, err := db.ZScore(t.Context(), "profile:nick:v1:terms", term+"\x00"+account).Result()
		if want && err != nil || !want && err != redis.Nil {
			t.Fatalf("term=%q account=%q want=%v err=%v", term, account, want, err)
		}
	}
	for _, account := range []string{"alice", "bob"} {
		post(account, `{"saveBio":true,"nickname":"星Nova🌙","signature":"hidden"}`, 200)
		check("nov", account, true)
		check("星n", account, true)
		check("a🌙", account, true)
		check("hidden", account, false)
	}
	post("alice", `{"save":true,"nickname":"ignored","card":2}`, 503)
	post("alice", `{"save":true,"nickname":"ignored","card":0}`, 200)
	post("alice", `{"saveBio":true,"nickname":"   "}`, 400)
	check("ignored", "alice", false)
	check("nov", "alice", true)
	post("alice", `{"saveBio":true,"nickname":"晨星星"}`, 200)
	check("nov", "alice", false)
	check("晨星", "alice", true)
	check("星", "alice", true)
	check("nov", "bob", true)
}
