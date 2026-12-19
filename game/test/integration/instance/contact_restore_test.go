package instance

import (
	"context"
	"encoding/json"
	"game/internal/team"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
)

func TestContactRestore(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	i.db = db
	p, _ := i.BasePosition("b")
	scoutOK(t, i.EstablishContact("a", "b", p))
	saved := i.saved
	first, _ := i.FirstContact("a", "b")
	for _, variant := range []string{"outsider", "duplicate", "position", "wrong_base", "valid"} {
		var cp checkpoint
		scoutOK(t, json.Unmarshal([]byte(saved), &cp))
		c := cp.Private.Contacts
		switch variant {
		case "outsider":
			c[0].Other = "unknown"
		case "duplicate":
			cp.Private.Contacts = append(c, c[0])
		case "position":
			c[0].Position.X = 999999
		case "wrong_base":
			c[0].Cause = "base"
			c[0].Position, _ = i.BasePosition("a")
		}
		raw, err := json.Marshal(cp)
		scoutOK(t, err)
		cache.Set("game_match:i", string(raw))
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		scoutOK(t, m.Recover(t.Context(), db))
		if variant != "valid" {
			if m.GetInstanceCount() != 0 {
				t.Fatal("accepted", variant)
			}
			continue
		}
		j, err := m.GetInstance("i")
		scoutOK(t, err)
		if got, ok := j.FirstContact("b", "a"); !ok || got != first || !j.CanChat("b", "a") {
			t.Fatal(got)
		}
	}
}
func TestLegacyContact(t *testing.T) {
	i := eventMatch(t, "a", "b", "c", "d")
	defer i.Stop()
	i.mu.Lock()
	defer i.mu.Unlock()
	l, err := team.New("duo", []string{"a", "b", "c", "d"})
	scoutOK(t, err)
	i.private.Lineup = l
	i.private.Linked[1] = true
	scoutOK(t, i.restoreContacts())
	scoutOK(t, i.restoreContacts())
	if i.ally("a") != "" || i.ally("c") != "d" || i.private.Linked != [2]bool{} {
		t.Fatal("legacy team")
	}
	for _, u := range []string{"c", "d"} {
		v := i.contactViews(u)
		if len(v) != 1 || !v[0].Teammate || v[0].Cause != "legacy" || v[0].At != 0 || v[0].relativeCell != nil || v[0].Discovered {
			t.Fatal(v)
		}
	}
}
