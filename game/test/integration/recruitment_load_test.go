package instance_test

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"game/internal/config"
	"game/internal/instance"
	"game/internal/power"
	"game/internal/visibility"
)

// Reuse the same four account IDs across independent simulations. Every valid
// command races a replay. A failed debit must leave the next sequence available.
func TestConcurrentRecruitmentAcrossMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := instance.NewTimedManager(time.Minute, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		m.Configure(config.Rules{InitialFood: 150, Interval: time.Second, Amount: 6})
		matches := make([]*instance.GameInstance, 32)
		users := []string{"a", "b", "c", "d"}
		for j := range matches {
			id := strconv.Itoa(j)
			i, err := m.CreateInstanceForRoom(id, id)
			if err != nil {
				t.Fatal(err)
			}
			matches[j] = i
			for _, u := range users {
				if _, err := i.Join("g", id, u); err != nil {
					t.Fatal(err)
				}
				seedRoles(t, i, u)
			}
			err = i.Grant(visibility.Grant{Viewer: "a", Target: "b", Source: visibility.Source{Kind: visibility.Event, ID: "scan"}, Fields: visibility.MilitaryPower, Expires: time.Now().Add(6 * time.Second)})
			if err != nil {
				t.Fatal(err)
			}
		}
		payload := []byte(`{"profession":"military","cost":3,"quantity":2}`)
		for seq := uint64(1); seq <= 10; seq++ {
			time.Sleep(time.Second)
			var group sync.WaitGroup
			var accepted atomic.Int64
			for _, i := range matches {
				for _, u := range users {
					for range 2 {
						group.Go(func() {
							if _, err := i.Recruit("g", u, seq, payload); err == nil {
								accepted.Add(1)
							}
						})
					}
				}
			}
			group.Wait()
			if accepted.Load() != int64(len(matches)*len(users)) {
				t.Fatalf("step %d: accepted %d", seq, accepted.Load())
			}
			synctest.Wait()
			for _, i := range matches {
				if i.CanView("a", "b", visibility.MilitaryPower) != (seq < 6) {
					t.Fatal("incorrect expiry", seq)
				}
				for _, u := range users {
					w, ok := i.Wallet(u)
					p, found := i.Gameplay(u)
					stats := p.Attributes()
					if !ok || !found || w.Recruitment.TotalSpent != int64(seq)*6-1 || w.Recruitment.Balance != 3 ||
						w.Resources[0] != 150-120*int64(seq/10) || stats.Population.Total() != 3+2*int(seq) ||
						stats.Power.Military.Effective != power.Points(1+seq*4)*power.One {
						t.Fatalf("instance %s player %s step %d: %+v %+v", i.GetID(), u, seq, w, stats)
					}
				}
			}
		}
	})
}
