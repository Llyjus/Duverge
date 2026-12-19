package instance_test

import (
	"context"
	"encoding/json"
	"game/internal/character"
	"game/internal/instance"
	"testing"
	"testing/synctest"
	"time"
)

func TestDecisiveSiege(t *testing.T) {
	for _, mode := range []string{"solo", "duo"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				i := match6D(t, mode)
				if _, _, e := i.Complete(); e == nil {
					t.Fatal("premature completion")
				}
				destroy6D(t, i, "c", "b", 1, 1, "1")
				destroy6D(t, i, "a", "c", 1, 3, "1")
				if i.GetState() != instance.StateRunning {
					t.Fatal("early win")
				}
				_, e := i.AddCharacter("a", character.Military, 1)
				productionOK(t, e)
				destroy6D(t, i, "a", "d", 3, 1, "4")
				c, created, e := i.Complete()
				productionOK(t, e)
				if c.Settlement == "" || created {
					t.Fatal("outcome missing")
				}
				var result instance.Settlement
				productionOK(t, json.Unmarshal([]byte(c.Settlement), &result))
				p := result.Players
				if result.Winner != 1 || p[0].Rank != 1 || p[0].Destroyed != 2 || p[0].Scouts == 0 || p[0].Lost != 2 || p[0].Loot[0] != 450 || len(result.Eliminations) != 3 {
					t.Fatal(result)
				}
				if mode == "duo" && (p[1].Rank != 1 || p[2].Rank != 2 || p[3].Rank != 2) || mode == "solo" && (result.WinnerID != "a" || p[1].Rank != 4 || p[2].Rank != 3 || p[3].Rank != 2) {
					t.Fatal(result)
				}
				if _, e = i.Move("g", "a", 5, "move", []byte(`{"dx":1}`)); e == nil {
					t.Fatal("input after victory")
				}
				again, _, e := i.Complete()
				if e != nil || again != c {
					t.Fatal("unstable retry")
				}
			})
		})
	}
}
func TestDuoTimeoutAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		var m *instance.Manager
		m = instance.NewTimedManager(time.Second, func(ctx context.Context, id string) error {
			calls++
			if calls == 1 {
				return context.DeadlineExceeded
			}
			_, _, err := m.CompleteInstance(ctx, id, accept6D{})
			return err
		})
		defer m.StopAll(context.Background())
		i, e := m.CreateMatch("match", "r", "duo", []string{"a", "b", "c", "d"})
		productionOK(t, e)
		for _, u := range []string{"a", "b", "c", "d"} {
			_, e = i.Join("g", "r", u)
			productionOK(t, e)
			seedRoles(t, i, u)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if calls != 0 || i.GetState() != instance.StateRunning {
			t.Fatal("timer ended match")
		}
		destroy6D(t, i, "a", "c", 1, 1, "1")
		scoutBase6C(t, i, "b", "d")
		productionOK(t, i.SetCharacterModifier("b", "b:1", 14000))
		id, e := i.StartBattle("siege", "b", "d", 0)
		productionOK(t, e)
		productionOK(t, order6(i, "b", 1, id, "deployBattle", "1"))
		productionOK(t, order6(i, "b", 2, id, "confirmBattle"))
		time.Sleep(instance.DefaultBattleWindow + time.Second)
		synctest.Wait()
		if calls != 2 || i.GetState() != instance.StateFinished || m.GetInstanceCount() != 0 {
			t.Fatal(calls, i.GetState())
		}
	})
}

type accept6D struct{}

func (accept6D) NotifyGameCompleted(_ context.Context, c instance.Completion) (bool, error) {
	if c.Settlement == "" {
		return false, context.Canceled
	}
	return true, nil
}

func TestObservedElimination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := match6D(t, "solo")
		destroy6D(t, i, "c", "b", 1, 1, "1")
		_, e := i.Spectate("g", "b", 2, "spectate", []byte(`{"target_id":"c"}`))
		productionOK(t, e)
		out := make(chan instance.Delivery, 100)
		i.EnableViews("b", "g", func(d instance.Delivery) {
			if d.Topic == "spectatorUpdate" {
				out <- d
			}
		})
		synctest.Wait()
		if len(out) == 0 {
			t.Fatal("no initial view")
		}
		for len(out) > 0 {
			<-out
		}
		destroy6D(t, i, "a", "c", 1, 3, "1")
		synctest.Wait()
		var last map[string]any
		for len(out) > 0 {
			last = nil
			productionOK(t, json.Unmarshal((<-out).Payload, &last))
		}
		if last["watching_id"] != "" || last["view"] != nil {
			t.Fatal("old spectator projection retained")
		}
		if _, e = i.Spectate("g", "b", 3, "spectate", []byte(`{"target_id":"c"}`)); e == nil {
			t.Fatal("observed eliminated player")
		}
	})
}

func TestShortSoloSiege(t *testing.T) {
	for _, users := range [][]string{{"a", "b"}, {"a", "b", "c"}} {
		synctest.Test(t, func(t *testing.T) {
			m := instance.NewTimedManager(0, func(context.Context, string) error { return nil })
			defer m.StopAll(context.Background())
			i, err := m.CreateMatch("match", "r", "solo", users)
			productionOK(t, err)
			if _, ok := i.BasePosition("d"); ok {
				t.Fatal("unoccupied base")
			}
			if _, err = i.Join("g", "r", "d"); err == nil {
				t.Fatal("outsider joined")
			}
			for j := len(users) - 1; j >= 0; j-- {
				_, err = i.Join("g", "r", users[j])
				productionOK(t, err)
				seedRoles(t, i, users[j])
			}
			winner := users[len(users)-1]
			if len(users) == 3 {
				destroy6D(t, i, "b", "a", 1, 1, "1")
				if i.GetState() != instance.StateRunning {
					t.Fatal("premature victory")
				}
				if _, err = i.Spectate("g", "a", 2, "spectate", []byte(`{"target_id":"d"}`)); err == nil {
					t.Fatal("spectating unoccupied slot")
				}
				_, err = i.Spectate("g", "a", 2, "spectate", []byte(`{"target_id":"c"}`))
				productionOK(t, err)
				destroy6D(t, i, "c", "b", 1, 3, "1")
			} else {
				destroy6D(t, i, "b", "a", 1, 1, "1")
			}
			c, created, err := i.Complete()
			productionOK(t, err)
			var result instance.Settlement
			productionOK(t, json.Unmarshal([]byte(c.Settlement), &result))
			if created || result.WinnerID != winner || result.Winner != len(users) || len(result.Players) != len(users) || len(result.Eliminations) != len(users)-1 {
				t.Fatal(result)
			}
			for j, p := range result.Players {
				if p.User != users[j] || p.Team != j+1 || p.Rank != len(users)-j {
					t.Fatal(p)
				}
			}
		})
	}
}
