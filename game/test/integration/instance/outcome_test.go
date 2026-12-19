package instance

import (
	"context"
	"encoding/json"
	"fmt"
	"game/internal/resourceevent"
	"game/internal/tile"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"testing"
	"time"
)

func TestDecisiveWriteConflict(t *testing.T) {
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	defer db.Close()
	cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
	m := NewTimedManager(time.Second, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	scoutOK(t, m.RecoverMemory(t.Context(), db))
	users := []string{"a", "b", "c", "d"}
	i, e := m.CreateMatch("i", "r", "duo", users)
	scoutOK(t, e)
	for _, u := range users {
		_, e = i.Join("g", "r", u)
		staffFixture(t, i, u)
		scoutOK(t, e)
	}
	for j, u := range users[:2] {
		v := users[j+2]
		target := target6C(t, i, u, v)
		scoutOK(t, i.SetCharacterModifier(u, u+":1", 14000))
		_, e = i.AttackBase("g", u, 1, target)
		scoutOK(t, e)
		data := fmt.Appendf(nil, `{"battle_id":"%d"}`, j+1)
		_, e = i.BattleAction("g", u, 2, "deployBattle", fmt.Appendf(nil, `{"battle_id":"%d","character_ids":["1"]}`, j+1))
		scoutOK(t, e)
		_, e = i.BattleAction("g", u, 3, "confirmBattle", data)
		scoutOK(t, e)
		if j == 1 {
			saved, e := cache.Get("game_match:i")
			scoutOK(t, e)
			cache.Set("game_match:i", "conflict")
			_, e = i.BattleAction("g", v, 1, "abandonBattle", data)
			s, _ := i.Gameplay(v)
			if e == nil || s.BaseHP() == 0 || i.GetState() != StateRunning {
				t.Fatal("partial victory")
			}
			cache.Set("game_match:i", saved)
		}
		_, e = i.BattleAction("g", v, 1, "abandonBattle", data)
		scoutOK(t, e)
	}
	raw, e := cache.Get("game_match:i")
	scoutOK(t, e)
	var meta memoryRecord
	scoutOK(t, json.Unmarshal([]byte(raw), &meta))
	if meta.Pending == nil || meta.Pending.Settlement == "" || meta.State != "pending" {
		t.Fatal(raw)
	}
	c, _, e := i.Complete()
	scoutOK(t, e)
	if *meta.Pending != c {
		t.Fatal("changed settlement")
	}
}

func TestWorkingSiteContact(t *testing.T) {
	m := NewManager()
	defer m.StopAll(context.Background())
	i, e := m.CreateMatch("i", "r", "duo", []string{"a", "b", "c", "d"})
	scoutOK(t, e)
	staffFixture(t, i, "b")
	// Use a crop beside a's base. Have b approach and work it without
	// scouting a's base. The empty crop alone must not establish contact.
	p := farm5(t, i, "a")
	shared6(t, i, p, "a")
	base, _ := i.BasePosition("a")
	scoutOK(t, i.SetRiverCrossing("b", "bridge", true))
	for !i.CanUseTile("b", p) {
		var bestDist int
		var found bool
		best := p
		for _, q := range i.ExplorationFrontier("b") {
			if q == base {
				continue
			}
			if d := q.Distance(p); !found || d < bestDist {
				best, bestDist, found = q, d, true
			}
		}
		if !found {
			t.Fatal("unreachable crop")
		}
		scoutOK(t, i.ScoutTile("b", best))
	}
	if i.ally("a") != "" {
		t.Fatal("empty site linked team")
	}
	scoutOK(t, i.AssignProducer("b", "b:2", p))
	if i.ally("a") != "b" || i.ally("b") != "a" {
		t.Fatal("missing contact")
	}
	scoutOK(t, i.RecallProducer("b", p))
	if i.ally("a") != "b" {
		t.Fatal("lost contact")
	}
}

func TestShortSoloCheckpoint(t *testing.T) {
	for _, users := range [][]string{{"b", "a"}, {"b", "a", "c"}} {
		cache := miniredis.RunT(t)
		db := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
		defer db.Close()
		cache.Set("room:r", `{"status":"in_game","gameInstanceId":"i"}`)
		recoverMatch := func() *Manager {
			m := NewTimedManager(0, func(context.Context, string) error { return nil })
			scoutOK(t, m.Recover(t.Context(), db))
			return m
		}
		m := recoverMatch()
		checkBases := func(i *GameInstance) {
			i.mu.RLock()
			defer i.mu.RUnlock()
			count := 0
			for _, cell := range i.board.Tiles {
				if cell.Building == tile.Base {
					count++
				}
			}
			if region, _, ok := resourceevent.Select(i.board, 1, 0, nil); !ok || len(region) != 16 {
				t.Fatal("missing event in short match")
			}
			if count != len(users) {
				t.Fatalf("got %d bases for %d players", count, len(users))
			}
		}
		original, err := m.CreateMatch("i", "r", "solo", users)
		scoutOK(t, err)
		checkBases(original)
		saved, err := cache.Get("game_match:i")
		scoutOK(t, err)
		scoutOK(t, m.StopAll(t.Context()))
		var cp checkpoint
		scoutOK(t, json.Unmarshal([]byte(saved), &cp))
		cp.Private.Lineup.Users[0], cp.Private.Lineup.Users[1] = "a", "b"
		corrupt, err := json.Marshal(cp)
		scoutOK(t, err)
		cache.Set("game_match:i", string(corrupt))
		bad := recoverMatch()
		if bad.GetInstanceCount() != 0 {
			t.Fatal("accepted reassigned seats")
		}
		scoutOK(t, bad.StopAll(t.Context()))
		cache.Set("game_match:i", saved)
		restored := recoverMatch()
		defer restored.StopAll(t.Context())
		i, err := restored.GetInstance("i")
		scoutOK(t, err)
		checkBases(i)
		if !i.MatchesLineup("solo", users) {
			t.Fatal("changed roster")
		}
	}
}
