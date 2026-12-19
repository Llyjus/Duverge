package instance

import (
	"context"
	"game/internal/visibility"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"time"
)

func TestPhase3BScheduledRollback(t *testing.T) {
	for _, operation := range []string{"income", "expiry", "recruit"} {
		t.Run(operation, func(t *testing.T) {
			cache := miniredis.RunT(t)
			db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
			defer db.Close()
			cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
			i, err := NewGameInstanceForRoom("i", "r")
			if err != nil {
				t.Fatal(err)
			}
			defer i.Stop()
			i.db = db
			i.deadline = time.Now().Add(time.Hour)
			if err = i.Start(); err != nil {
				t.Fatal(err)
			}
			for _, user := range []string{"a", "b"} {
				if _, err = i.Join("g", "r", user); err != nil {
					t.Fatal(err)
				}
			}
			staffFixture(t, i, "a")
			g := visibility.Grant{Viewer: "a", Target: "b", Source: visibility.Source{Kind: visibility.Event, ID: "fog"}, Fields: visibility.Food, Expires: time.Now().Add(time.Minute)}
			if err = i.Grant(g); err != nil {
				t.Fatal(err)
			}
			id := incomePrefix + "a"
			if operation == "expiry" {
				id = expiryPrefix + g.Key()
			}
			now := time.Now().Add(-time.Hour)
			if err = i.tasks.Reschedule(id, now.Add(time.Minute), now); err != nil {
				t.Fatal(err)
			}
			if operation == "expiry" {
				g.Expires = now.Add(time.Minute)
				i.private.Grants[g.Key()] = g
			}
			if err = i.persistLocked(); err != nil {
				t.Fatal(err)
			}
			before := i.private.clone()
			task, _ := i.tasks.Get(id)
			revision := i.revision
			cache.Set("game_match:i", "replacement")
			apply := func() error {
				if operation == "recruit" {
					_, err := i.Recruit("g", "a", 1, []byte(`{"profession":"military","cost":1,"quantity":1}`))
					return err
				}
				_, _, err := i.step(false)
				return err
			}
			if err = apply(); err != errSuperseded {
				t.Fatal(err)
			}
			again, ok := i.tasks.Get(id)
			if !ok || !task.Due.Equal(again.Due) || before.Wallets["a"] != i.private.Wallets["a"] || len(i.private.Grants) != 1 || i.private.Revision != before.Revision || i.revision != revision || i.players["a"].Sequence != 0 || len(i.gameplay["a"].Roster()) != 3 {
				t.Fatal("failed transaction leaked")
			}
			if operation == "expiry" && i.CanView("a", "b", visibility.Food) {
				t.Fatal("stale authorization")
			}
			cache.Set("game_match:i", i.saved)
			if err = apply(); err != nil {
				t.Fatal(err)
			}
			m := NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
			defer m.StopAll(context.Background())
			if err = m.Recover(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			restored, err := m.GetInstance("i")
			if err != nil {
				t.Fatal(err)
			}
			wallet, _ := restored.Wallet("a")
			if wallet != i.private.Wallets["a"] {
				t.Fatal("double credit", wallet)
			}
			if operation == "recruit" {
				if wallet.Recruitment.TotalSpent != 1 {
					t.Fatal(wallet)
				}
				if _, err = restored.Recruit("g", "a", 1, []byte(`{"profession":"military","cost":1,"quantity":1}`)); err == nil {
					t.Fatal("accepted replay")
				}
			}
		})
	}
}
