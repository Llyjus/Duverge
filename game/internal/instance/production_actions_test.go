package instance

import (
	"fmt"
	"game/internal/character"
	"game/internal/fog"
	"game/internal/tile"
	"game/internal/visibility"
	"math"
	"testing"
	"testing/synctest"
	"time"
)

func sitePayload(i *GameInstance, u string, p tile.Position, id string) []byte {
	r, _ := i.knowledge[u].Fog.Relative(p)
	extra := ""
	if id != "" {
		extra = fmt.Sprintf(`,"character_id":%q`, id)
	}
	return fmt.Appendf(nil, `{"x":%d,"y":%d%s}`, r.X, r.Y, extra)
}
func TestPhase5CActions(t *testing.T) {
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	p, q := farm5(t, i, "a"), findMine(t, i)
	_, e := i.AddCharacter("a", character.Production, 1)
	scoutOK(t, e)
	run := func(g string, seq uint64, kind string, b []byte, valid bool) {
		t.Helper()
		_, e := i.ProductionAction(g, "a", seq, kind, b)
		if (e == nil) != valid {
			t.Fatal(seq, kind, string(b), e)
		}
	}
	a := sitePayload(i, "a", p, "2")
	run("wrong", 1, "assignProduction", a, false)
	run("g", 1, "assignProduction", sitePayload(i, "a", q, "2"), false)
	run("g", 1, "assignProduction", sitePayload(i, "a", p, "1"), false)
	run("g", 1, "assignProduction", a, true)
	run("g", 1, "recallProduction", sitePayload(i, "a", p, ""), false)
	run("g", 2, "replaceProduction", sitePayload(i, "a", p, "4"), true)
	scoutOK(t, i.ScoutTile("a", q))
	pair := fmt.Appendf(nil, `{"from":%s,"to":%s}`, sitePayload(i, "a", p, ""), sitePayload(i, "a", q, ""))
	run("g", 3, "transferProduction", pair, true)
	run("g", 4, "assignProduction", a, true)
	run("g", 5, "swapProduction", pair, true)
	if i.board.Tiles[i.cell(p)].Occupant.CharacterID != "a:4" {
		t.Fatal("swap")
	}
	run("g", 6, "recallProduction", sitePayload(i, "a", q, ""), true)
	g := visibility.Grant{Viewer: "b", Target: "a", Source: visibility.Source{Kind: visibility.Hero, ID: "lens"}, Fields: visibility.WorkerEfficiency}
	scoutOK(t, i.Grant(g))
	v, _ := i.View("b", "a")
	for _, row := range v.Fields["worker_efficiency"].([]map[string]any) {
		if len(row) != 1 || row["efficiency"] != int64(100) {
			t.Fatal(v)
		}
	}
	g.Fields = visibility.WorkerAssignments | visibility.OreProduction
	scoutOK(t, i.Grant(g))
	check := func(want int) {
		v, _ := i.View("b", "a")
		if len(v.Fields["worker_assignments"].([]map[string]any)) != want || len(v.Fields) != 2 {
			t.Fatal(v)
		}
	}
	check(0)
	approachReward(t, i, "b", p)
	scoutOK(t, i.ScoutTile("b", p))
	check(1)
	scoutOK(t, i.ConcealRegion("b", []tile.Position{p}))
	check(0)
	m, _ := i.MapView("b")
	for _, x := range m.Tiles {
		if x.Occupied {
			t.Fatal(x)
		}
	}
	scoutOK(t, i.Revoke("b", "a", g.Source))
	if v, _ := i.View("b", "a"); len(v.Fields) != 0 {
		t.Fatal(v)
	}
}
func TestPhase5CContention(t *testing.T) {
	users := []string{"a", "b", "c", "d"}
	i := eventMatch(t, users...)
	defer i.Stop()
	p := farm5(t, i, "a")
	ready := make(chan struct{})
	done := make(chan error, 4)
	for _, u := range users {
		if i.knowledge[u].Fog.Knowledge(p) != fog.Scouted {
			approachReward(t, i, u, p)
			scoutOK(t, i.ScoutTile(u, p))
		}
		b := sitePayload(i, u, p, "2")
		go func() { <-ready; _, e := i.ProductionAction("g", u, 1, "assignProduction", b); done <- e }()
	}
	close(ready)
	wins := 0
	for range users {
		if <-done == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
	for _, u := range users {
		m, _ := i.MapView(u)
		seen := 0
		for _, x := range m.Tiles {
			if x.Occupied {
				seen++
			}
		}
		if seen != 1 {
			t.Fatal(u, seen)
		}
	}
}
func TestPhase5CRedis(t *testing.T) {
	_, i, cache, _ := memoryFixture(t)
	_, e := i.Join("g", "r", "a")
	staffFixture(t, i, "a")
	scoutOK(t, e)
	p := farm5(t, i, "a")
	a, b := sitePayload(i, "a", p, "2"), sitePayload(i, "a", p, "")
	before := cache.CommandCount()
	for j := uint64(1); j <= 100; j += 2 {
		_, e := i.ProductionAction("g", "a", j, "assignProduction", a)
		scoutOK(t, e)
		_, e = i.ProductionAction("g", "a", j+1, "recallProduction", b)
		scoutOK(t, e)
	}
	if n := cache.CommandCount() - before; n != 0 {
		t.Fatalf("%d Redis commands", n)
	}
}
func TestPhase5CHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := eventMatch(t, "a", "b", "c", "d")
		defer i.Stop()
		for _, u := range []string{"a", "b", "c", "d"} {
			scoutOK(t, i.AssignProducer(u, u+":2", farm5(t, i, u)))
		}
		time.Sleep(time.Hour)
		scoutOK(t, i.flushResources(time.Now()))
		for _, u := range []string{"a", "b", "c", "d"} {
			if i.private.Wallets[u].FoodDebt != 360*15-150 {
				t.Fatal(u, i.private.Wallets[u])
			}
		}
	})
}

func TestPhase5CWriteRollback(t *testing.T) {
	i := eventMatch(t, "a", "b")
	defer i.Stop()
	p := farm5(t, i, "a")
	approachReward(t, i, "b", p)
	scoutOK(t, i.ScoutTile("b", p))
	original := i.knowledge["b"].Revision
	i.private.Revision = math.MaxUint64
	b := sitePayload(i, "a", p, "2")
	_, e := i.ProductionAction("g", "a", 1, "assignProduction", b)
	if e == nil || i.players["a"].Sequence != 0 || i.knowledge["b"].Revision != original || i.board.Tiles[i.cell(p)].Occupant.CharacterID != "" || len(i.private.Events.Sites) > 0 {
		t.Fatal("partial transaction")
	}
	i.private.Revision = 1000
	_, e = i.ProductionAction("g", "a", 1, "assignProduction", b)
	scoutOK(t, e)
}
