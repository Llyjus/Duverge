package integrationtest

import (
	"context"
	"gateway/internal/roster"
	"github.com/alicebob/miniredis/v2"
	"strings"
	"testing"
)

func TestLoadoutResolution(t *testing.T) {
	db := newTestRedisClient(miniredis.RunT(t).Addr())
	defer db.Close()
	ctx := context.Background()
	const key = "profile:squads:v1:me"
	const saved = `{"revision":7,"book":{"slots":[{"name":"一","ids":[6,0,1,2,3,18,6,7,8,9,27,12,13,14,15,17]}]}}`
	if err := db.Set(ctx, key, saved, 0).Err(); err != nil {
		t.Fatal(err)
	}
	const request = `{"slot":0,"revision":7}`
	data, err := roster.ResolveLoadout(ctx, db, "me", []byte(request))
	if err != nil || !strings.Contains(string(data), `["hero-6","unit-0"`) {
		t.Fatal(string(data), err)
	}
	if _, err := roster.ResolveLoadout(ctx, db, "other", []byte(request)); err == nil {
		t.Fatal("cross-account read")
	}
	for _, bad := range []string{`{"slot":-1}`, `{"slot":0,"revision":6}`, `{"slot":0,"user":"me"}`, `{"slot":0,"templateIds":[]}`, `{"slot":10}`} {
		if _, err := roster.ResolveLoadout(ctx, db, "me", []byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	temporary := strings.Replace(string(data), "hero-6", "hero-2", 1)
	if out, err := roster.ResolveLoadout(ctx, db, "me", []byte(temporary)); err != nil || string(out) != temporary {
		t.Fatal(err)
	}
	if db.Get(ctx, key).Val() != saved {
		t.Fatal("temporary loadout modified saved book")
	}
}
