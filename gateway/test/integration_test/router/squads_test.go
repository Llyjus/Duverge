package router_test

import (
	"encoding/json"
	"gateway/internal/router"
	"gateway/internal/service/auth"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestAccountSquads(t *testing.T) {
	srv := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer db.Close()
	jwt, err := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "test", Audience: "test", TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(nil, db, nil, time.Second, jwt, nil, nil)
	request := func(id, method, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/profile/squads", strings.NewReader(body))
		if id != "" {
			token, err := jwt.Issue(id)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token.Value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("status %d expected %d: %s", w.Code, status, w.Body.String())
		}
		return strings.TrimSpace(w.Body.String())
	}
	request("", "GET", "", 401)
	request("", "PUT", "{}", 401)
	request("", "PATCH", "{}", 401)
	empty := request("one", "GET", "", 200)
	slot := `{"name":"远征","ids":[6,0,1,2,3,18,6,7,8,9,27,12,13,14,15,17]}`
	body := `{"revision":0,"book":{"active":9,"slots":[` + strings.Repeat(slot+",", 9) + strings.Replace(slot, "远征", "十号", 1) + `]}}`
	for _, bad := range []string{
		`{"user":"other",` + body[1:], strings.Replace(body, "9,", "10,", 1), strings.Replace(body, "远征", "一二三四五六七八九", 1),
		strings.Replace(body, "6,0", "7,0", 1), strings.Replace(body, "0,1", "0,0", 1), strings.Replace(body, "0,1", "12,1", 1),
		strings.Replace(body, "6,0,", "6,", 1), strings.Replace(body, slot+",", "", 1), body + "{}",
	} {
		request("one", "PUT", bad, 400)
	}
	first := request("one", "PUT", body, 200)
	srv.FastForward(365 * 24 * time.Hour)
	if got := request("one", "GET", "", 200); got != first || !strings.Contains(got, "十号") {
		t.Fatal(got)
	}
	if request("other", "GET", "", 200) != empty {
		t.Fatal("cross-account leak")
	}
	updated := request("one", "PUT", strings.Replace(first, "十号", "晨星", 1), 200)
	if request("one", "PUT", first, 409) != updated || request("one", "GET", "", 200) != updated {
		t.Fatal("stale writer")
	}
	var result struct {
		Revision int
		Book     struct {
			Active int
			Slots  []struct {
				Name string
				IDs  []int
			}
		}
	}
	if json.Unmarshal([]byte(updated), &result) != nil || result.Revision != 2 || result.Book.Active != 9 || len(result.Book.Slots) != 10 || result.Book.Slots[9].Name != "晨星" {
		t.Fatal(updated)
	}
}

func TestSquadPatchAndLegacyUpgrade(t *testing.T) {
	srv := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer db.Close()
	jwt, err := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "test", Audience: "test", TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Issue("owner")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(nil, db, nil, time.Second, jwt, nil, nil)
	request := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/profile/squads", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	type slot struct {
		Name string
		IDs  []int
	}
	type snapshot struct {
		Revision int
		Book     struct {
			Active int
			Slots  []slot
		}
	}
	decode := func(rec *httptest.ResponseRecorder, want int) snapshot {
		t.Helper()
		var got snapshot
		if rec.Code != want || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("status %d expected %d: %s", rec.Code, want, rec.Body.String())
		}
		return got
	}
	check := func(got, want snapshot) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("unexpected squad change: got %+v, want %+v", got, want)
		}
	}
	const ids = `[6,0,1,2,3,18,6,7,8,9,27,12,13,14,15,17]`
	legacy := `{"revision":0,"book":{"active":2,"slots":[{"name":"一","ids":` + ids + `},{"name":"二","ids":` + ids + `},{"name":"三","ids":` + ids + `}]}}`
	state := decode(request("PUT", legacy), 200)
	if state.Revision != 1 || state.Book.Active != 2 || len(state.Book.Slots) != 10 {
		t.Fatal(state)
	}
	for i, s := range state.Book.Slots {
		if s.Name == "" || len(s.IDs) != 16 {
			t.Fatalf("invalid expanded slot %d: %+v", i, s)
		}
		if i < 3 {
			raw, _ := json.Marshal(s.IDs)
			if s.Name != []string{"一", "二", "三"}[i] || string(raw) != ids {
				t.Fatalf("legacy slot %d changed: %+v", i, s)
			}
		}
	}
	check(decode(request("GET", ""), 200), state)
	for _, bad := range []string{
		`{"revision":1,"name":"漏槽"}`,
		`{"revision":1,"ids":` + ids + `}`,
		`{"revision":1,"slot":-1,"name":"越界"}`,
		`{"revision":1,"slot":10,"name":"越界"}`,
		`{"revision":1,"active":10}`,
		`{"revision":1,"slot":0,"name":"   "}`,
		`{"revision":1,"slot":0,"name":"🌙🌙🌙🌙星"}`,
		`{"revision":1,"slot":0,"ids":[1,2]}`,
		`{"revision":1,"slot":0,"ids":` + strings.Replace(ids, "0,1", "0,0", 1) + `}`,
	} {
		if rec := request("PATCH", bad); rec.Code != 400 {
			t.Fatalf("%s: status %d, body %s", bad, rec.Code, rec.Body.String())
		}
	}
	check(decode(request("GET", ""), 200), state)
	state.Revision++
	state.Book.Slots[0].Name = "🌙🌙🌙🌙"
	check(decode(request("PATCH", `{"revision":1,"slot":0,"name":"  🌙🌙🌙🌙  "}`), 200), state)
	check(decode(request("PATCH", `{"revision":1,"active":9}`), 409), state)
	state.Revision++
	state.Book.Active = 0
	check(decode(request("PATCH", `{"revision":2,"active":0}`), 200), state)
	state.Revision++
	state.Book.Slots[9].IDs = []int{1, 5, 4, 3, 2, 1, 11, 10, 9, 8, 7, 17, 16, 15, 14, 13}
	check(decode(request("PATCH", `{"revision":3,"slot":9,"ids":[1,5,4,3,2,1,11,10,9,8,7,17,16,15,14,13]}`), 200), state)
	check(decode(request("GET", ""), 200), state)

	// Two writers share one revision. The loser must receive the committed snapshot.
	gate := make(chan struct{})
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, body := range []string{`{"revision":4,"slot":1,"name":"东"}`, `{"revision":4,"slot":2,"name":"西"}`} {
		go func() { <-gate; replies <- request("PATCH", body) }()
	}
	close(gate)
	winner, loser := <-replies, <-replies
	if winner.Code == 409 {
		winner, loser = loser, winner
	}
	saved := decode(winner, 200)
	check(decode(loser, 409), saved)
	check(decode(request("GET", ""), 200), saved)
	state.Revision++
	east := state
	east.Book.Slots = slices.Clone(state.Book.Slots)
	east.Book.Slots[1].Name = "东"
	state.Book.Slots[2].Name = "西"
	if !reflect.DeepEqual(saved, east) {
		check(saved, state)
	}
}
