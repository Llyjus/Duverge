package instance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"game/internal/character"
	"game/internal/config"
	"game/internal/economy"
	"game/internal/instance"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/visibility"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func grant3b(fields visibility.Mask) visibility.Grant {
	return visibility.Grant{Viewer: "a", Target: "b", Source: visibility.Source{Kind: visibility.Event, ID: "fog"}, Fields: fields}
}
func must3b(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func wallet3b(t *testing.T, i *instance.GameInstance, u string) instance.Wallet {
	t.Helper()
	w, ok := i.Wallet(u)
	if !ok {
		t.Fatal(u)
	}
	return w
}
func tick3b(d time.Duration) { time.Sleep(d); synctest.Wait() }

const one3b = `{"profession":"military","cost":1,"quantity":1}`

func TestPhase3BViews(t *testing.T) {
	for bit, key := range []string{"resources.food", "resources.origin_ore", "resources.crystal_ore", "resources.tier1_core", "resources.tier2_core", "resources.tier3_core", "resources.mana_stone", "recruitment.balance", "population.military", "population.production", "population.exploration", "power.military", "power.production", "power.exploration", "preset", "characters", "technology"} {
		t.Run(key, func(t *testing.T) {
			i := gameplayMatch(t, "a", "b", "c")
			g := grant3b(1 << bit)
			must3b(t, i.Grant(g))
			v, ok := i.View("a", "b")
			parts := strings.Split(key, ".")
			if !ok || len(v.Fields) != 1 || v.Fields[parts[0]] == nil {
				t.Fatal(v)
			}
			if len(parts) == 2 {
				m := v.Fields[parts[0]].(map[string]int64)
				if _, ok := m[parts[1]]; !ok || len(m) != 1 {
					t.Fatal(m)
				}
				if key == "recruitment.balance" && m[parts[1]] != 2 {
					t.Fatal("wrong starting free balance", m)
				}
				if bit > 0 && bit < 7 && m[parts[1]] != 0 {
					t.Fatal("missing known zero")
				}
			}
			if i.CanView("b", "a", g.Fields) || i.CanView("c", "b", g.Fields) || !i.CanView("a", "a", visibility.All) {
				t.Fatal("bad direction")
			}
			must3b(t, i.Revoke("a", "b", g.Source))
			cleared, _ := i.View("a", "b")
			if len(cleared.Fields) != 0 || cleared.Revision <= v.Revision {
				t.Fatal(cleared)
			}
		})
	}
	t.Run("unknown identities", func(t *testing.T) {
		i := gameplayMatch(t, "a")
		if i.CanView("ghost", "ghost", visibility.Food) || i.CanView("a", "a", 0) {
			t.Fatal("phantom grant")
		}
		if _, ok := i.View("ghost", "a"); ok {
			t.Fatal("unknown viewer")
		}
	})
	t.Run("source union and cleanup", func(t *testing.T) {
		i := gameplayMatch(t, "a", "b", "c")
		g := grant3b(visibility.Food | visibility.BaseHP)
		must3b(t, i.Grant(g))
		h := grant3b(visibility.Food | visibility.Preset)
		h.Source.Kind = visibility.Tech
		must3b(t, i.Grant(h))
		h.Target = "c"
		must3b(t, i.Grant(h))
		if i.ResolvePermissions("a", "b") != (g.Fields|h.Fields)&^visibility.BaseHP {
			t.Fatal("missing source")
		}
		must3b(t, i.RevokeBySource("a", h.Source))
		if i.ResolvePermissions("a", "b") != g.Fields&^visibility.BaseHP || i.ResolvePermissions("a", "c") != 0 {
			t.Fatal("wrong revocation")
		}
	})
	t.Run("removed source", func(t *testing.T) {
		i := gameplayMatch(t, "a", "b")
		g := grant3b(visibility.Food)
		g.Source = visibility.Source{Kind: visibility.Character, ID: "a:1"}
		must3b(t, i.Grant(g))
		must3b(t, i.RemoveCharacter("a", "a:1"))
		if i.CanView("a", "b", visibility.Food) {
			t.Fatal("orphaned")
		}
	})
	t.Run("eliminated viewer and target", func(t *testing.T) {
		i := gameplayMatch(t, "a", "b")
		g := grant3b(visibility.All)
		must3b(t, i.Grant(g))
		g.Viewer, g.Target = "b", "a"
		must3b(t, i.Grant(g))
		must3b(t, i.TransitionPlayer("b", player.Eliminated))
		if i.ResolvePermissions("a", "b")|i.ResolvePermissions("b", "a") != 0 || i.Grant(g) == nil {
			t.Fatal("leaked")
		}
	})
	t.Run("expiry and renewal", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a", "b")
			g := grant3b(visibility.CrystalOre)
			g.Expires = time.Now().Add(time.Second)
			must3b(t, i.Grant(g))
			g.Expires = g.Expires.Add(time.Second)
			must3b(t, i.Grant(g))
			tick3b(time.Second)
			if !i.CanView("a", "b", g.Fields) {
				t.Fatal("stale expiry")
			}
			tick3b(time.Second)
			if i.CanView("a", "b", g.Fields) || len(i.GetTasksByOwner(scheduler.Player, "a")) != 4 {
				t.Fatal("still active")
			}
		})
	})
	t.Run("delivery and redaction", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a", "b")
			out := make(chan instance.Delivery, 10)
			enable := func() { i.EnableViews("a", "g", func(d instance.Delivery) { out <- d }); synctest.Wait() }
			enable()
			if len(out) != 6 || (<-out).Topic != "mapSnapshot" || (<-out).Topic != "explorationUpdate" || (<-out).Topic != "survivalUpdate" || (<-out).Topic != "productionUpdate" {
				t.Fatal("missing initial map or private views", len(out))
			}
			<-out
			<-out
			must3b(t, i.ApplyResources("b", economy.Change{Resource: economy.Food, Delta: 7}))
			synctest.Wait()
			if len(out) != 0 {
				t.Fatal("hidden change disclosed")
			}
			g := grant3b(visibility.Food)
			must3b(t, i.Grant(g))
			synctest.Wait()
			if len(out) != 1 {
				t.Fatal(len(out))
			}
			d := <-out
			if d.Viewer != "a" || d.Topic != "playerViewUpdate" || !strings.Contains(string(d.Payload), `"food":307`) {
				t.Fatal(d)
			}
			must3b(t, i.RevokeBySource("a", g.Source))
			synctest.Wait()
			if len(out) != 1 || !strings.Contains(string((<-out).Payload), `"view":{}`) {
				t.Fatal("no clear")
			}
			_, err := i.Reconnect("g", "a")
			must3b(t, err)
			enable()
			if len(out) != 6 || (<-out).Topic != "mapSnapshot" || (<-out).Topic != "explorationUpdate" || (<-out).Topic != "survivalUpdate" || (<-out).Topic != "productionUpdate" {
				t.Fatal("missing replay")
			}
		})
	})
}
func TestPhase3BRecruit(t *testing.T) {
	for _, p := range character.Professions() {
		for cost := 1; cost <= 5; cost++ {
			t.Run(fmt.Sprintf("%s/cost%d", p, cost), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					i := gameplayMatch(t, "u")
					must3b(t, i.SetRecruitmentAmount("u", 10))
					tick3b(30 * time.Second)
					data := []byte(fmt.Sprintf(`{"profession":%q,"cost":%d,"quantity":2}`, p, cost))
					update, err := i.Recruit("g", "u", 1, data)
					must3b(t, err)
					if update.Revision != 2 || strings.Contains(string(update.State), "recruitment") {
						t.Fatal(string(update.State))
					}
					s := gameplayState(t, i, "u")
					roster := s.Roster()
					template, _ := s.Loadout().Lookup(p, cost)
					if len(roster) != 5 || roster[3].ID == roster[4].ID || !roster[3].Template.Equal(template) || !roster[4].Template.Equal(template) {
						t.Fatal(roster)
					}
					a := s.Attributes()
					pop, pow := a.Population, a.Power
					if pop.Total() != 5 || pow.Military.Effective+pow.Production.Effective+pow.Exploration.Effective != 3000+2*template.Base {
						t.Fatal(a)
					}
					w := wallet3b(t, i, "u")
					if w.Resources != (economy.Inventory{210}) || w.Recruitment.Balance != 13-2*int64(cost) || w.Recruitment.TotalSpent != 2*int64(cost)-1 {
						t.Fatal(w)
					}
				})
			})
		}
	}
	t.Run("late join and duplicate", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a")
			tick3b(75 * time.Second)
			for range 2 {
				_, err := i.Join("g", "r", "b")
				must3b(t, err)
			}
			seedRoles(t, i, "b")
			_, err := i.Reconnect("g", "b")
			must3b(t, err)
			if wallet3b(t, i, "b").Recruitment.Balance != 4 || len(i.GetTasksByOwner(scheduler.Player, "b")) != 4 {
				t.Fatal("duplicate credit")
			}
			tick3b(15 * time.Second)
			a, b := wallet3b(t, i, "a"), wallet3b(t, i, "b")
			if a.FoodDebt != 0 || a.Resources[0] != 30 || a.Recruitment.Balance != 5 || b.Resources[0] != 270 || b.Recruitment.Balance != 5 {
				t.Fatal("phase drift")
			}
		})
	})
	t.Run("interval pause and spending", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a", "b")
			for _, u := range []string{"a", "b"} {
				must3b(t, i.ApplyResources(u, economy.Change{Resource: economy.Food, Delta: 300}))
			}
			tick3b(45 * time.Second)
			must3b(t, i.PauseRecruitment("a"))
			must3b(t, i.SetRecruitmentInterval("a", 10*time.Second))
			_, err := i.Recruit("g", "a", 1, []byte(one3b))
			must3b(t, err)
			tick3b(30 * time.Second)
			if p, err := i.GetRecruitmentProgress("a"); p != 0.5 || err != nil {
				t.Fatal(p, err)
			}
			must3b(t, i.ResumeRecruitment("a"))
			tick3b(5*time.Second - time.Nanosecond)
			if wallet3b(t, i, "a").Recruitment.Balance != 3 {
				t.Fatal("early")
			}
			tick3b(time.Nanosecond)
			if wallet3b(t, i, "a").Recruitment.Balance != 4 || wallet3b(t, i, "b").Recruitment.Balance != 4 {
				t.Fatal("wrong cycle")
			}
		})
	})
	t.Run("locked custom passive and modifiers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t)
			_, err := i.JoinWithLoadout("g", "r", "a", customPreset(t))
			must3b(t, err)
			seedRoles(t, i, "a")
			tick3b(30 * time.Second)
			_, err = i.Join("g", "r", "a")
			must3b(t, err)
			_, err = i.Recruit("g", "a", 1, []byte(one3b))
			must3b(t, err)
			must3b(t, i.SetCharacterModifier("a", "a:4", 500))
			s := gameplayState(t, i, "a")
			if !reflect.DeepEqual(s.GlobalPassives(), []string{"alpha", "beta"}) || s.Attributes().Power.Military.Effective != 2968 || s.Roster()[0].Modifier != 0 {
				t.Fatal(s)
			}
		})
	})
	t.Run("concurrent sequence", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a")
			must3b(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 30}))
			tick3b(60 * time.Second)
			var successes atomic.Int32
			var wg sync.WaitGroup
			for range 30 {
				wg.Go(func() {
					if _, err := i.Recruit("g", "a", 1, []byte(one3b)); err == nil {
						successes.Add(1)
					}
				})
			}
			wg.Wait()
			if successes.Load() != 1 || wallet3b(t, i, "a").Recruitment.Balance != 4 {
				t.Fatal(successes.Load())
			}
			if _, err := i.Move("g", "a", 1, "move", []byte(`{"dx":1}`)); err == nil {
				t.Fatal("replay")
			}
			_, err := i.Move("g", "a", 2, "move", []byte(`{"dx":1}`))
			must3b(t, err)
			if _, err = i.Recruit("g", "a", 2, []byte(one3b)); err == nil {
				t.Fatal("move replay")
			}
		})
	})
	t.Run("elimination stops accrual", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a")
			tick3b(30 * time.Second)
			must3b(t, i.TransitionPlayer("a", player.Eliminated))
			tick3b(time.Minute)
			if wallet3b(t, i, "a").Recruitment.Balance != 3 {
				t.Fatal("credit after elimination")
			}
			if _, err := i.Recruit("g", "a", 1, []byte(one3b)); err == nil {
				t.Fatal("dead recruitment")
			}
		})
	})
	t.Run("failed batch preserves sequence", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			i := gameplayMatch(t, "a")
			tick3b(30 * time.Second)
			if _, err := i.Recruit("g", "a", 1, []byte(strings.Replace(one3b, "quantity\":1", "quantity\":5", 1))); err == nil {
				t.Fatal("overdraft")
			}
			if wallet3b(t, i, "a").Recruitment.Balance != 3 || len(gameplayState(t, i, "a").Roster()) != 3 {
				t.Fatal("partial batch")
			}
			_, err := i.Recruit("g", "a", 1, []byte(one3b))
			must3b(t, err)
			u, err := i.Reconnect("g", "a")
			must3b(t, err)
			if u.Revision != 2 || !strings.Contains(string(u.State), `"sequence":1`) {
				t.Fatal(u)
			}
		})
	})
}

func TestPhase3BStorage(t *testing.T) {
	for _, mode := range []string{"memory", "checkpoint", "fenced", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			cache := miniredis.RunT(t)
			db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
			defer db.Close()
			cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
			load := func() *instance.Manager {
				m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
				m.Configure(config.Rules{InitialFood: 127, Interval: time.Hour, Amount: 3})
				recoverMatches := m.Recover
				if mode == "memory" {
					recoverMatches = m.RecoverMemory
				}
				must3b(t, recoverMatches(t.Context(), db))
				return m
			}
			m := load()
			defer func() { m.StopAll(context.Background()) }()
			i, err := m.CreateInstanceForRoom("i", "r")
			must3b(t, err)
			n := cache.CommandCount()
			for _, user := range []string{"a", "b"} {
				_, err = i.Join("g", "r", user)
				must3b(t, err)
			}
			must3b(t, i.PauseRecruitment("a"))
			must3b(t, i.Grant(grant3b(visibility.Food)))
			must3b(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -5}))
			if mode == "memory" {
				if cache.CommandCount() != n {
					t.Fatal("hot path redis")
				}
				return
			}
			if mode == "fenced" {
				cache.Set("game_match:i", "replacement")
				if i.ResumeRecruitment("a") == nil || i.RevokeBySource("a", grant3b(1).Source) == nil || i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 1}) == nil {
					t.Fatal("accepted stale write")
				}
			} else {
				must3b(t, m.StopAll(context.Background()))
				if mode == "legacy" {
					raw, _ := cache.Get("game_match:i")
					var cp map[string]json.RawMessage
					must3b(t, json.Unmarshal([]byte(raw), &cp))
					delete(cp, "Private")
					delete(cp, "Tasks")
					data, _ := json.Marshal(cp)
					cache.Set("game_match:i", string(data))
				}
				m = load()
				i, err = m.GetInstance("i")
				must3b(t, err)
			}
			w := wallet3b(t, i, "a")
			tasks := i.GetTasksByOwner(scheduler.Player, "a")
			income, ok := i.GetTask("game/recruitment/a")
			if !ok || len(tasks) != 4 || w.Recruitment.Amount != 3 {
				t.Fatal(w, tasks)
			}
			if mode == "legacy" {
				if w.Resources[0] != 127 || income.Paused {
					t.Fatal(w, tasks)
				}
				return
			}
			if w.Resources[0] != 122 || !income.Paused || !i.CanView("a", "b", visibility.Food) {
				t.Fatal(w, tasks)
			}
		})
	}
}
