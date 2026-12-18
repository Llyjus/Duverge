package instance

import (
	"context"
	"encoding/json"
	"game/internal/fog"
	"game/internal/tile"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func checkFog(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Walk real legal four-direction steps to a guaranteed nearby mine.
func findMine(t *testing.T, i *GameInstance) tile.Position {
	t.Helper()
	base, _ := i.BasePosition("a")
	for n := 0; n < 5; n++ {
		frontier := i.ExplorationFrontier("a")
		for _, p := range frontier {
			cell, _ := i.board.At(p)
			if cell.Mine.OriginOre > 0 {
				return p
			}
		}
		for _, p := range frontier {
			if p.Distance(base) <= 3 {
				checkFog(t, i.ScoutTile("a", p))
			}
		}
	}
	t.Fatal("no reachable origin mine")
	return tile.Position{}
}

func TestPhase4BMapDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewTimedManager(0, func(context.Context, string) error { return nil })
		defer m.StopAll(context.Background())
		i, err := m.CreateInstanceForRoom("i", "r")
		checkFog(t, err)
		for _, user := range []string{"a", "b", "c", "d"} {
			_, err = i.Join("g", "r", user)
			checkFog(t, err)
		}
		out := make(chan Delivery, 64)
		send := func(d Delivery) {
			switch d.Topic {
			case "mapSnapshot", "mapUpdate", "fogUpdate":
				out <- d
			}
		}
		for _, user := range []string{"a", "b", "c", "d"} {
			i.EnableViews(user, "g", send)
		}
		synctest.Wait()
		if len(out) != 4 {
			t.Fatal(len(out))
		}
		for len(out) > 0 {
			d := <-out
			var view MapView
			checkFog(t, json.Unmarshal(d.Payload, &view))
			if d.Topic != "mapSnapshot" || d.Viewer != view.Viewer || len(view.Tiles) != 2 || view.Revision != 1 {
				t.Fatal(d.Topic, view)
			}
		}
		mine := findMine(t, i)
		checkFog(t, i.ScoutTile("a", mine))
		checkFog(t, i.DiscoverTile("b", mine))
		synctest.Wait()
		for len(out) > 0 {
			d := <-out
			if d.Viewer != "a" && d.Viewer != "b" {
				t.Fatal("foreign map push")
			}
		}
		a, _ := i.MapView("a")
		b, _ := i.MapView("b")
		checkFog(t, i.SetMineRemaining(mine, tile.Deposit{OriginOre: 17}))
		checkFog(t, i.DiscoverTile("b", mine))
		synctest.Wait()
		if len(out) != 1 {
			t.Fatal("expected only scout update", len(out))
		}
		d := <-out
		var diff MapView
		checkFog(t, json.Unmarshal(d.Payload, &diff))
		if d.Topic != "mapUpdate" || d.Viewer != "a" || diff.BaseRevision != a.Revision || len(diff.Tiles) != 1 || diff.Tiles[0].OriginOre != 17 {
			t.Fatal(d.Topic, diff)
		}
		if got, _ := i.MapView("b"); !reflect.DeepEqual(got, b) || i.CanUseTile("b", mine) {
			t.Fatal("history updated")
		}
		if !i.CanUseTile("a", mine) {
			t.Fatal("mine unavailable")
		}
		checkFog(t, i.ConcealRegion("a", []tile.Position{mine, mine}))
		synctest.Wait()
		if len(out) != 1 {
			t.Fatal("not batched")
		}
		d = <-out
		var hidden MapView
		checkFog(t, json.Unmarshal(d.Payload, &hidden))
		if d.Topic != "fogUpdate" || len(hidden.Hidden) != 1 || len(hidden.Tiles) != 0 || hidden.Hidden[0] != (relativeCell{diff.Tiles[0].X, diff.Tiles[0].Y}) {
			t.Fatal(hidden)
		}
		_, err = i.Reconnect("other", "a")
		checkFog(t, err)
		i.EnableViews("a", "other", send)
		synctest.Wait()
		if len(out) != 1 {
			t.Fatal("missing reconnect")
		}
		d = <-out
		if d.Topic != "mapSnapshot" || d.Gateway != "other" {
			t.Fatal(d)
		}
	})
}

func TestPhase4BCheckpointAndRollback(t *testing.T) {
	db := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	defer client.Close()
	const room = `{"status":"in_game","gameInstanceId":"i"}`
	db.Set("room:r", room)
	load := func() *Manager {
		m := NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
		checkFog(t, m.Recover(t.Context(), client))
		return m
	}
	m := load()
	defer m.StopAll(context.Background())
	i, err := m.CreateInstanceForRoom("i", "r")
	checkFog(t, err)
	for _, u := range []string{"a", "b"} {
		_, err = i.Join("g", "r", u)
		checkFog(t, err)
	}
	mine := findMine(t, i)
	checkFog(t, i.ScoutTile("a", mine))
	checkFog(t, i.DiscoverTile("b", mine))
	checkFog(t, i.SetRiverCrossing("a", "bridge", true))
	checkFog(t, i.SetMineRemaining(mine, tile.Deposit{OriginOre: 13}))
	a, _ := i.MapView("a")
	b, _ := i.MapView("b")
	frontier := i.ExplorationFrontier("a")
	db.Set("room:r", `{"status":"waiting"}`)
	if i.ConcealRegion("a", []tile.Position{mine}) != errSuperseded || i.SetMineRemaining(mine, tile.Deposit{}) != errSuperseded || i.SetRiverCrossing("a", "bridge", false) != errSuperseded {
		t.Fatal("lost persistence fence")
	}
	if now, _ := i.MapView("a"); !reflect.DeepEqual(a, now) || !i.board.Permissions.CanTraverse("a", tile.Water) {
		t.Fatal("rollback failed")
	}
	db.Set("room:r", room)
	checkFog(t, m.StopAll(context.Background()))
	n := load()
	defer n.StopAll(context.Background())
	j, err := n.GetInstance("i")
	checkFog(t, err)
	for user, want := range map[string]MapView{"a": a, "b": b} {
		got, ok := j.MapView(user)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatal("bad restore", user, got, want)
		}
	}
	if !slices.Equal(frontier, j.ExplorationFrontier("a")) || !j.board.Permissions.CanTraverse("a", tile.Water) || j.board.Permissions.CanTraverse("b", tile.Water) {
		t.Fatal("bad restored frontier")
	}
	if j.knowledge["b"].Fog.Knowledge(mine) != fog.Discovered {
		t.Fatal("lost historical intel")
	}
}

func TestPhase4BMemoryNoIO(t *testing.T) {
	_, i, cache, _ := memoryFixture(t)
	_, err := i.Join("g", "r", "a")
	checkFog(t, err)
	p := i.ExplorationFrontier("a")[0]
	cache.SetError("ERR no I/O allowed")
	defer cache.SetError("")
	checkFog(t, i.DiscoverTile("a", p))
	checkFog(t, i.ScoutTile("a", p))
	checkFog(t, i.ConcealRegion("a", []tile.Position{p}))
}
