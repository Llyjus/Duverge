package instance

import (
	"context"
	"encoding/json"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/production"
	"game/internal/resourceevent"
	"game/internal/tile"
	"game/internal/world"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func farm5(t *testing.T, i *GameInstance, user string) tile.Position {
	t.Helper()
	base, _ := i.BasePosition(user)
	for _, p := range i.board.Neighbors(base) {
		c, _ := i.board.At(p)
		if c.InfiniteCrop {
			return p
		}
	}
	t.Fatal("missing initial farm")
	return tile.Position{}
}
func balance5(t *testing.T, i *GameInstance, user string, id economy.ID, want int64) {
	t.Helper()
	w, _ := i.Wallet(user)
	got, err := w.Resources.Get(id)
	if err != nil || got != want {
		t.Fatalf("%s resource %v got %d want %d", user, id, got, want)
	}
}

func TestPhase5AClocks(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		a, b := farm5(t, i, "a"), farm5(t, i, "b")
		high, err := i.AddCharacter("a", character.Production, 5)
		scoutOK(t, err)
		scoutOK(t, i.AssignProducer("a", high.ID, a))
		scoutOK(t, i.AssignProducer("b", "b:2", b))
		if i.AssignProducer("a", "a:2", a) == nil || i.AssignProducer("c", "c:2", a) == nil {
			t.Fatal("double assignment")
		}
		if i.CancelTask(productionPrefix+"a") == nil {
			t.Fatal("reserved task unprotected")
		}
		waitScout(4 * time.Second)
		scoutOK(t, i.SetProductionInterval("a", 5*time.Second))
		if d, ok := i.GetProductionInterval("a"); !ok || d != 5*time.Second {
			t.Fatal(d)
		}
		waitScout(3*time.Second - time.Nanosecond)
		balance5(t, i, "a", economy.Food, 150)
		waitScout(time.Nanosecond)
		balance5(t, i, "a", economy.Food, 165)
		balance5(t, i, "b", economy.Food, 150)
		scoutOK(t, i.SetProductionEfficiency("a", high.ID, 150))
		scoutOK(t, i.AddProductionModifier("a", "tech", 120))
		scoutOK(t, i.AddProductionModifier("a", "weather", 110))
		waitScout(5 * time.Second)
		balance5(t, i, "a", economy.Food, 155)
		balance5(t, i, "b", economy.Food, 135)
		scoutOK(t, i.RemoveProductionModifier("a", "weather"))
		scoutOK(t, i.RecallProducer("a", a))
		waitScout(5 * time.Second)
		if _, ok := i.GetTask(productionPrefix + "a"); ok {
			t.Fatal("idle wake")
		}
	})
}
func TestPhase5ATransferAndTrap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a")
		defer i.Stop()
		p := farm5(t, i, "a")
		mine := findMine(t, i)
		scoutOK(t, i.ScoutTile("a", mine))
		scoutOK(t, i.RemoveCharacter("a", "a:3"))
		scoutOK(t, i.AssignProducer("a", "a:2", p))
		time.Sleep(6 * time.Second)
		base, _ := i.BasePosition("a")
		if i.TransferProducer("a", p, base) == nil {
			t.Fatal("invalid destination")
		}
		scoutOK(t, i.TransferProducer("a", p, mine))
		time.Sleep(4 * time.Second)
		scoutOK(t, i.ConcealRegion("a", []tile.Position{mine}))
		balance5(t, i, "a", economy.Food, 280)
		balance5(t, i, "a", economy.OriginOre, 0)
		time.Sleep(5 * time.Second)
		if i.RecallProducer("a", mine) == nil {
			t.Fatal("recall while trapped")
		}
		scoutOK(t, i.ScoutTile("a", mine))
		time.Sleep(5 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		balance5(t, i, "a", economy.OriginOre, 0)
		time.Sleep(10 * time.Second)
		scoutOK(t, i.RecallProducer("a", mine))
		balance5(t, i, "a", economy.OriginOre, 3)
	})
}
func TestPhase5ADepletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c", "d")
		defer i.Stop()
		for u := range i.players {
			scoutOK(t, i.RemoveCharacter(u, u+":3"))
		}
		mine := findMine(t, i)
		scoutOK(t, i.ScoutTile("a", mine))
		scoutOK(t, i.DiscoverTile("b", mine))
		approachReward(t, i, "d", mine)
		scoutOK(t, i.ScoutTile("d", mine))
		if c, _ := i.board.At(mine); c.Mine.OriginOre != 30 || world.DefaultConfig().CrystalOre != 30 {
			t.Fatal(c)
		}
		scoutOK(t, i.AssignProducer("a", "a:2", mine))
		if i.AssignProducer("d", "d:2", mine) == nil {
			t.Fatal("shared mine")
		}
		scoutOK(t, i.SetMineRemaining(mine, tile.Deposit{OriginOre: 5}))
		before, _ := i.MapView("b")
		unknown, _ := i.MapView("c")
		time.Sleep(10 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		after, _ := i.MapView("b")
		if !reflect.DeepEqual(before, after) {
			t.Fatal("historical amount leaked")
		}
		balance5(t, i, "a", economy.OriginOre, 3)
		time.Sleep(10 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		balance5(t, i, "a", economy.OriginOre, 5)
		if cell, _ := i.board.At(mine); cell != (tile.Tile{Terrain: tile.Plains}) {
			t.Fatal(cell)
		}
		if !i.CanUseTile("a", mine) || !i.CanUseTile("d", mine) || i.knowledge["b"].Fog.Knowledge(mine) != fog.Unknown {
			t.Fatal("wrong depletion visibility")
		}
		if got, _ := i.MapView("c"); !reflect.DeepEqual(got, unknown) {
			t.Fatal("revealed mine")
		}
		if i.gameplay["a"].Roster()[1].Status != character.Idle || i.AssignProducer("a", "a:2", mine) == nil {
			t.Fatal("depleted assignment")
		}
		if _, ok := i.GetTask(productionPrefix + "a"); ok {
			t.Fatal("empty mine ticking")
		}
		for seed := int64(0); seed < 10000; seed++ {
			_, p, ok := resourceevent.Select(i.board, seed, 0, nil)
			if ok && p == mine {
				return
			}
		}
		t.Fatal("depleted land not eligible for hidden rewards")
	})
}
func TestPhase5ACrystalAndModifiers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a")
		defer i.Stop()
		base, _ := i.BasePosition("a")
		for n, cell := range i.board.Tiles {
			p := i.position(n)
			if cell.Mine.CrystalOre == 0 || base.Distance(p) <= 5 {
				continue
			}
			approachReward(t, i, "a", p)
			scoutOK(t, i.ScoutTile("a", p))
			scoutOK(t, i.AssignProducer("a", "a:2", p))
			time.Sleep(15 * time.Second)
			scoutOK(t, i.AddProductionModifier("a", "tech", 200))
			balance5(t, i, "a", economy.CrystalOre, 2)
			time.Sleep(5 * time.Second)
			scoutOK(t, i.SetProductionRates("a", production.Rates{Food: 12, OriginOre: 4, CrystalOre: 1}))
			balance5(t, i, "a", economy.CrystalOre, 5)
			time.Sleep(10 * time.Second)
			scoutOK(t, i.TransitionPlayer("a", player.Eliminated))
			balance5(t, i, "a", economy.CrystalOre, 7)
			if _, ok := i.GetTask(productionPrefix + "a"); ok || i.board.Tiles[n].Occupant.CharacterID != "" {
				t.Fatal("eliminated owner")
			}
			return
		}
		t.Fatal("missing crystal")
	})
}
func TestPhase5ACheckpoint(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	i.db = db
	p := findMine(t, i)
	scoutOK(t, i.ScoutTile("a", p))
	scoutOK(t, i.DiscoverTile("b", p))
	scoutOK(t, i.SetMineRemaining(p, tile.Deposit{OriginOre: 3}))
	scoutOK(t, i.AssignProducer("a", "a:2", p))
	scoutOK(t, i.AddProductionModifier("a", "skill", 120))
	task, _ := i.GetTask(productionPrefix + "a")
	saved := i.saved
	cache.Set("game_match:i", "conflict")
	if _, _, err := i.stepLocked(false, task.Due); err != errSuperseded {
		t.Fatal(err)
	}
	if cell, _ := i.board.At(p); cell.Mine.OriginOre != 3 || cell.Occupant.CharacterID != "a:2" || i.knowledge["b"].Fog.Knowledge(p) != fog.Discovered {
		t.Fatal("partial rollback", cell)
	}
	balance5(t, i, "a", economy.OriginOre, 0)
	cache.Set("game_match:i", saved)
	load := func() *GameInstance {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		scoutOK(t, m.Recover(t.Context(), db))
		j, err := m.GetInstance("i")
		scoutOK(t, err)
		scoutOK(t, m.StopAll(context.Background()))
		return j
	}
	j := load()
	restored, ok := j.GetTask(task.ID)
	if !ok || !task.Due.Equal(restored.Due) || j.board.Tiles[j.cell(p)].Occupant.CharacterID != "a:2" {
		t.Fatal(restored)
	}
	var cp checkpoint
	scoutOK(t, json.Unmarshal([]byte(saved), &cp))
	if !reflect.DeepEqual(cp.Private.Production, j.private.Production) {
		t.Fatal("lost ledger")
	}
	_, _, err := i.stepLocked(false, task.Due)
	scoutOK(t, err)
	k := load()
	if c, _ := k.board.At(p); c != (tile.Tile{Terrain: tile.Plains}) || k.knowledge["b"].Fog.Knowledge(p) != fog.Unknown {
		t.Fatal(c)
	}
	balance5(t, k, "a", economy.OriginOre, 3)
}

func TestPhase5AMultipleWorkersAndFoodRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a")
		defer i.Stop()
		p := farm5(t, i, "a")
		mine := findMine(t, i)
		scoutOK(t, i.ScoutTile("a", mine))
		c, err := i.AddCharacter("a", character.Production, 4)
		scoutOK(t, err)
		scoutOK(t, i.AssignProducer("a", "a:2", mine))
		scoutOK(t, i.AssignProducer("a", c.ID, p))
		scoutOK(t, i.SetProductionTileMultiplier("a", p, 150))
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: -300}))
		if state, _ := i.Survival("a"); state.Shortages != 0 {
			t.Fatal("premature famine")
		}
		time.Sleep(10 * time.Second)
		_, err = i.Reconnect("g", "a")
		scoutOK(t, err)
		balance5(t, i, "a", economy.Food, 0)
		if w, _ := i.Wallet("a"); w.FoodDebt != 17 {
			t.Fatal(w)
		}
		scoutOK(t, i.ApplyResources("a", economy.Change{Resource: economy.Food, Delta: 17}))
		balance5(t, i, "a", economy.OriginOre, 3)
		if state, _ := i.Survival("a"); state.Shortages != 0 {
			t.Fatal("food did not recover")
		}
	})
}

func TestPhase5AMineHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b")
		defer i.Stop()
		p := findMine(t, i)
		scoutOK(t, i.ScoutTile("a", p))
		approachReward(t, i, "b", p)
		scoutOK(t, i.ScoutTile("b", p))
		scoutOK(t, i.SetMineRemaining(p, tile.Deposit{OriginOre: 1}))
		scoutOK(t, i.AssignProducer("a", "a:2", p))
		time.Sleep(5 * time.Second)
		scoutOK(t, i.RecallProducer("a", p))
		scoutOK(t, i.SetProductionInterval("b", time.Second))
		scoutOK(t, i.AssignProducer("b", "b:2", p))
		time.Sleep(5 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		balance5(t, i, "a", economy.OriginOre, 0)
		balance5(t, i, "b", economy.OriginOre, 1)
		if i.gameplay["b"].Roster()[1].Status != character.Idle {
			t.Fatal("worker stuck")
		}
	})
}

func TestPhase5AMemoryAndLegacy(t *testing.T) {
	_, i, cache, _ := memoryFixture(t)
	_, err := i.Join("g", "r", "a")
	staffFixture(t, i, "a")
	scoutOK(t, err)
	before, err := cache.Get("game_match:i")
	scoutOK(t, err)
	cache.SetError("ERR unexpected production I/O")
	defer cache.SetError("")
	scoutOK(t, i.AssignProducer("a", "a:2", farm5(t, i, "a")))
	task, _ := i.GetTask(productionPrefix + "a")
	i.mu.Lock()
	_, _, err = i.stepLocked(false, task.Due)
	i.mu.Unlock()
	scoutOK(t, err)
	balance5(t, i, "a", economy.Food, 285)
	cache.SetError("")
	after, err := cache.Get("game_match:i")
	scoutOK(t, err)
	if before != after {
		t.Fatal("memory metadata rewritten")
	}

	cfg := world.DefaultConfig()
	cfg.OriginOre, cfg.CrystalOre = 100, 100
	old, err := newWithWorld("legacy", "r", &worldRecord{1, 42, cfg, map[string]int{}}, nil)
	scoutOK(t, err)
	defer old.Stop()
	scoutOK(t, old.Start())
	_, err = old.Join("g", "r", "a")
	staffFixture(t, old, "a")
	scoutOK(t, err)
	mine := findMine(t, old)
	if cell, _ := old.board.At(mine); cell.Mine.OriginOre != 100 {
		t.Fatal("legacy ore overwritten", cell)
	}
}

func TestPhase5AConcurrentMatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		matches := make([]*GameInstance, 32)
		for n := range matches {
			id := string(rune('A' + n))
			i, err := m.CreateInstanceForRoom(id, "r"+id)
			scoutOK(t, err)
			for _, u := range []string{"a", "b", "c", "d"} {
				_, err = i.Join("g", "r"+id, u)
				staffFixture(t, i, u)
				scoutOK(t, err)
				scoutOK(t, i.AssignProducer(u, u+":2", farm5(t, i, u)))
			}
			matches[n] = i
		}
		waitScout(time.Minute)
		for _, i := range matches {
			for _, u := range []string{"a", "b", "c", "d"} {
				balance5(t, i, u, economy.Food, 210)
			}
		}
	})
}

func TestDefaultMineDuration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		duration time.Duration
	}{{"origin", 100 * time.Second}, {"crystal", 150 * time.Second}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				i := eventMatch(t, "a")
				defer i.Stop()
				base, _ := i.BasePosition("a")
				for n, c := range i.board.Tiles {
					p := i.position(n)
					id, rate, stock := economy.OriginOre, int64(3), c.Mine.OriginOre
					if tc.name == "crystal" {
						id, rate, stock = economy.CrystalOre, 2, c.Mine.CrystalOre
					}
					if stock != 30 || (tc.name == "origin" && base.Distance(p) > 4) {
						continue
					}
					approachReward(t, i, "a", p)
					scoutOK(t, i.ScoutTile("a", p))
					scoutOK(t, i.AssignProducer("a", "a:2", p))
					time.Sleep(tc.duration - time.Millisecond)
					scoutOK(t, i.flushResources(time.Now()))
					balance5(t, i, "a", id, 30-rate)
					time.Sleep(time.Millisecond)
					scoutOK(t, i.flushResources(time.Now()))
					balance5(t, i, "a", id, 30)
					if cell, _ := i.board.At(p); cell != (tile.Tile{Terrain: tile.Plains}) {
						t.Fatal(cell)
					}
					return
				}
				t.Fatal("missing mine")
			})
		})
	}
}

func TestGeneratedCropIncome(t *testing.T) {
	for kind, want := range map[tile.CropKind]int64{tile.Berry: 15, tile.Wheat: 30, tile.ExoticFruit: 60} {
		t.Run(string(kind), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				i := eventMatch(t, "a")
				defer i.Stop()
				for n, c := range i.board.Tiles {
					if c.Crop != kind {
						continue
					}
					p := i.position(n)
					if !i.CanUseTile("a", p) {
						approachReward(t, i, "a", p)
						scoutOK(t, i.ScoutTile("a", p))
					}
					scoutOK(t, i.AssignProducer("a", "a:2", p))
					time.Sleep(10 * time.Second)
					scoutOK(t, i.flushResources(time.Now()))
					balance5(t, i, "a", economy.Food, 300-30+want)
					return
				}
				t.Fatal("missing crop")
			})
		})
	}
}
