package instance

import (
	"context"
	"encoding/json"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/resourceevent"
	"game/internal/tile"
	"game/internal/world"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func eventMatch(t *testing.T, users ...string) *GameInstance {
	t.Helper()
	i, err := newWithWorld("i", "r", &worldRecord{1, 42, world.DefaultConfig(), map[string]int{}}, nil)
	scoutOK(t, err)
	scoutOK(t, i.Start())
	for _, u := range users {
		_, err = i.Join("g", "r", u)
		staffFixture(t, i, u)
		scoutOK(t, err)
	}
	return i
}
func TestPhase4ETimeline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c", "d")
		defer i.Stop()
		for _, u := range []string{"a", "b", "c", "d"} {
			scoutOK(t, i.RemoveCharacter(u, u+":3"))
		}
		time.Sleep(30 * time.Minute)
		_, err := i.Reconnect("g", "a")
		scoutOK(t, err)
		s := i.private.Events
		if s.Index != 9 || len(s.Pending) != 9 || !s.Due.Equal(i.createdAt.Add(35*time.Minute)) {
			t.Fatal(s)
		}
		counts := map[economy.ID]int{}
		for _, id := range s.Pending {
			counts[id]++
		}
		if counts[economy.Tier1Core] != 4 || counts[economy.Tier2Core] != 2 || counts[economy.Tier3Core] != 1 || counts[economy.ManaStone] != 2 {
			t.Fatal(counts)
		}
		if i.CancelTask(resourceTask) == nil {
			t.Fatal("unprotected schedule")
		}
		for u, w := range i.private.Wallets {
			if w.Recruitment.Balance != 7 || w.FoodDebt != 3300 {
				t.Fatal(u, w)
			}
		}
		for u := range i.players {
			v, _ := i.MapView(u)
			if len(v.Tiles) > 2 {
				t.Fatal("event revealed tiles", u)
			}
		}
	})
}
func TestPhase4ERetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a")
		defer i.Stop()
		scoutOK(t, i.RemoveCharacter("a", "a:3"))
		orig := slices.Clone(i.board.Tiles)
		for j := range i.board.Tiles {
			i.board.Tiles[j].InfiniteCrop = true
		}
		time.Sleep(180 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		if i.private.Events.Index != 0 || !i.private.Events.Due.Equal(time.Now().Add(10*time.Second)) {
			t.Fatal(i.private.Events)
		}
		i.board.Tiles = orig
		time.Sleep(10 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		if i.private.Events.Index != 1 || !i.private.Events.Due.Equal(i.createdAt.Add(6*time.Minute)) {
			t.Fatal(i.private.Events)
		}
	})
}
func approachReward(t *testing.T, i *GameInstance, u string, p tile.Position) {
	t.Helper()
	if !i.board.Permissions.RiverCrossing[u]["bridge"] {
		scoutOK(t, i.SetRiverCrossing(u, "bridge", true))
	}
	for range len(i.board.Tiles) {
		if i.knowledge[u].Fog.CanScout(i.board, p) {
			return
		}
		ps := i.ExplorationFrontier(u)
		if len(ps) == 0 {
			t.Fatal("unreachable")
		}
		best := ps[0]
		for _, q := range ps {
			if q.Distance(p) < best.Distance(p) {
				best = q
			}
		}
		scoutOK(t, i.ScoutTile(u, best))
	}
	t.Fatal("no path")
}
func TestPhase4ETieAndPrivateClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b")
		defer i.Stop()
		_, p, ok := resourceevent.Select(i.board, i.worldRecord.Seed, 0, nil)
		if !ok {
			t.Fatal("no target")
		}
		for _, u := range []string{"a", "b"} {
			approachReward(t, i, u, p)
			scoutOK(t, i.DiscoverTile(u, p))
			_, err := i.Explore("g", u, 1, manualTarget(i, u, p))
			scoutOK(t, err)
		}
		i.private.Events.Pending = map[int]economy.ID{i.cell(p): economy.Tier1Core}
		i.private.Events.Index = 1
		out := make(chan Delivery, 100)
		for _, u := range []string{"a", "b"} {
			i.EnableViews(u, "g", func(d Delivery) { out <- d })
		}
		synctest.Wait()
		time.Sleep(10 * time.Second)
		err := i.ApplyResources("a")
		scoutOK(t, err)
		synctest.Wait()
		winner := resourceevent.Winner(i.worldRecord.Seed^int64(i.cell(p)), 1, []string{"b", "a"})
		for _, u := range []string{"a", "b"} {
			w, _ := i.Wallet(u)
			n, _ := w.Resources.Get(economy.Tier1Core)
			if (u == winner) != (n == 1) || !i.CanUseTile(u, p) {
				t.Fatal(u, w)
			}
		}
		if len(i.private.Events.Pending) != 0 {
			t.Fatal("duplicate")
		}
		_, err = i.Reconnect("g", "a")
		scoutOK(t, err)
		i.EnableViews("a", "g", func(d Delivery) { out <- d })
		synctest.Wait()
		count := 0
		for len(out) > 0 {
			d := <-out
			if d.Topic == "resourceSpawned" {
				t.Fatal("public spawn")
			}
			if d.Topic != "resourceClaimed" {
				continue
			}
			count++
			var payload map[string]any
			scoutOK(t, json.Unmarshal(d.Payload, &payload))
			if d.Viewer != winner || len(payload) != 4 || payload["resource"] != "tier1_core" || payload["amount"] != float64(1) {
				t.Fatal(d.Viewer, payload)
			}
		}
		if count != 1 {
			t.Fatal("notices", count, winner)
		}
	})
}

func TestPhase4EWorkerAndWaterReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c", "d")
		defer i.Stop()
		region, _, ok := resourceevent.Select(i.board, i.worldRecord.Seed, 0, nil)
		if !ok {
			t.Fatal("region")
		}
		crop, water := region[0], region[1]
		i.board.Tiles[i.cell(crop)] = tile.Tile{Terrain: tile.Plains, InfiniteCrop: true}
		i.board.Tiles[i.cell(water)] = tile.Tile{Terrain: tile.Water, WaterKind: tile.Fresh}
		// Keep the approach clear of other freshwater so this is the first source.
		for j, tileData := range i.board.Tiles {
			if tileData.IsFreshWater() && j != i.cell(water) {
				i.board.Tiles[j].WaterKind = tile.Sea
			}
		}
		for _, u := range []string{"a", "b", "c", "d"} {
			scoutOK(t, i.RemoveCharacter(u, u+":3"))
			approachReward(t, i, u, crop)
			scoutOK(t, i.ScoutTile(u, crop))
			if i.knowledge[u].Fog.Knowledge(water) != fog.Scouted {
				scoutOK(t, i.ScoutTile(u, water))
			}
		}
		scoutOK(t, i.AssignProducer("a", "a:2", crop))
		_, err := i.AssignWater("g", "b", 1, bindWater)
		scoutOK(t, err)
		// Adding a crop changes the sampling pool. Choose a seed covering both.
		for seed := int64(0); ; seed++ {
			r, _, valid := resourceevent.Select(i.board, seed, 0, nil)
			if valid && slices.Contains(r, crop) && slices.Contains(r, water) {
				i.worldRecord.Seed = seed
				break
			}
			if seed > 10000 {
				t.Fatal("missing seed")
			}
		}
		time.Sleep(180 * time.Second)
		scoutOK(t, i.flushResources(time.Now()))
		for _, u := range []string{"a", "b", "c", "d"} {
			for _, p := range []tile.Position{crop, water} {
				if i.knowledge[u].Fog.Knowledge(p) != fog.Discovered {
					t.Fatal("lost known terrain", u, p)
				}
			}
		}
		if i.RecallProducer("a", crop) == nil || i.RemoveCharacter("a", "a:2") == nil {
			t.Fatal("removed trapped worker")
		}
		life, _ := i.Survival("b")
		if !life.Interrupted || !life.Deadline.Equal(time.Now().Add(180*time.Second)) {
			t.Fatal(life)
		}
		approachReward(t, i, "c", crop)
		scoutOK(t, i.ScoutTile("c", crop))
		if i.gameplay["a"].Roster()[1].Status != character.Trapped {
			t.Fatal("foreign rescue")
		}
		approachReward(t, i, "a", crop)
		scoutOK(t, i.ScoutTile("a", crop))
		if i.gameplay["a"].Roster()[1].Status != character.Working {
			t.Fatal("owner rescue")
		}
		scoutOK(t, i.RecallProducer("a", crop))
	})
}
func TestPhase4ECheckpoint(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	i := eventMatch(t, "a")
	defer i.Stop()
	scoutOK(t, i.RemoveCharacter("a", "a:3"))
	i.db = db
	scoutOK(t, i.persistLocked())
	original := i.saved
	cache.Set("game_match:i", "conflict")
	at := i.private.Events.Due
	_, _, err := i.stepLocked(false, at)
	if err != errSuperseded || i.private.Events.Index != 0 || len(i.private.Events.Pending) != 0 {
		t.Fatal("event rollback", err)
	}
	cache.Set("game_match:i", original)
	_, _, err = i.stepLocked(false, at)
	scoutOK(t, err)
	s := i.private.Events.clone()
	if len(s.Pending) != 1 {
		t.Fatal(s)
	}
	load := func() *Manager {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		scoutOK(t, m.Recover(t.Context(), db))
		return m
	}
	m := load()
	defer m.StopAll(context.Background())
	j, err := m.GetInstance("i")
	scoutOK(t, err)
	if !reflect.DeepEqual(s, j.private.Events) {
		t.Fatal("lost reward", s, j.private.Events)
	}
	for n := range s.Pending {
		p := i.position(n)
		approachReward(t, j, "a", p)
		scoutOK(t, j.DiscoverTile("a", p))
		original = j.saved
		cache.Set("game_match:i", "conflict")
		if err := j.ScoutTile("a", p); err != errSuperseded {
			t.Fatal(err)
		}
		if len(j.private.Events.Pending) != 1 || j.CanUseTile("a", p) {
			t.Fatal("claim rollback")
		}
		cache.Set("game_match:i", original)
		scoutOK(t, j.ScoutTile("a", p))
	}
	scoutOK(t, m.StopAll(context.Background()))
	next := load()
	defer next.StopAll(context.Background())
	k, err := next.GetInstance("i")
	scoutOK(t, err)
	w, _ := k.Wallet("a")
	n, _ := w.Resources.Get(economy.Tier1Core)
	if n != 1 || len(k.private.Events.Pending) != 0 || k.private.Events.Claims["a"] != 1 {
		t.Fatal(w, k.private.Events)
	}
}

func TestPhase4EAutoScoutReopens(t *testing.T) {
	scoutClock(t, func(t *testing.T, i *GameInstance) {
		scoutOK(t, i.SetRiverCrossing("a", "bridge", true))
		scoutOK(t, i.AddExplorationModifier("a", "fast", 100000))
		for _, u := range []string{"b", "c", "d"} {
			scoutOK(t, i.RemoveCharacter(u, u+":3"))
		}
		waitScout(179 * time.Second)
		v, _ := i.ExplorationView("a")
		if !v.Paused {
			t.Fatal(v)
		}
		waitScout(time.Second)
		v, _ = i.ExplorationView("a")
		if v.Paused || v.Target == nil {
			t.Fatal("fog didn't reopen exploration", v)
		}
		waitScout(time.Second)
		w, _ := i.Wallet("a")
		n, _ := w.Resources.Get(economy.Tier1Core)
		if n != 1 {
			t.Fatal("automatic scouting missed reward", w)
		}
		assertCells(t, i, "a", 441)
	})
}

func TestPhase4ERejectCorruptCheckpoint(t *testing.T) {
	i := eventMatch(t, "a")
	defer i.Stop()
	original := i.private.Events.clone()
	for _, change := range []func(*eventState){
		func(s *eventState) { s.Index = 1 },
		func(s *eventState) { s.Due = s.Due.Add(time.Second) },
		func(s *eventState) { s.Pending = map[int]economy.ID{-1: economy.Tier1Core} },
		func(s *eventState) { s.Claims = map[string]uint64{"missing": 1} },
		func(s *eventState) { s.Sites = map[int]tile.Worker{1: {OwnerID: "unknown"}} },
	} {
		i.private.Events = original.clone()
		change(&i.private.Events)
		if i.restoreEvents(map[string]bool{}) == nil {
			t.Fatal("corrupt event accepted", i.private.Events)
		}
	}
}

func TestPhase4EManyMatches(t *testing.T) {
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
			}
			matches[n] = i
		}
		waitScout(3 * time.Minute)
		for _, i := range matches {
			i.mu.RLock()
			s := i.private.Events.clone()
			i.mu.RUnlock()
			if s.Index != 1 || len(s.Pending) != 1 || !s.Due.Equal(i.createdAt.Add(6*time.Minute)) {
				t.Fatal(s)
			}
		}
	})
}
