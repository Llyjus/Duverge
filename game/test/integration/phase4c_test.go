package instance_test

import (
	"encoding/json"
	"game/internal/exploration"
	"game/internal/fog"
	"game/internal/world"
	"reflect"
	"testing"
)

func TestPhase4CReplay(t *testing.T) {
	b, err := world.Generate(42, world.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	b.Permissions.GrantRiverCrossing("alice", "bridge")
	f, err := fog.New(b, "alice", b.Bases[0])
	if err != nil {
		t.Fatal(err)
	}
	s := exploration.New(77)
	if s.Apply(b, f, []byte(`{"mode":"directional","x":500,"y":500}`)) != nil || s.SetMultiplier("famine", 50) != nil {
		t.Fatal("setup")
	}
	for range 9 {
		if _, err := s.Complete(b, f); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(s)
	var saved exploration.State
	if err != nil || json.Unmarshal(raw, &saved) != nil {
		t.Fatal("checkpoint")
	}
	other, err := fog.Restore(b, "alice", b.Bases[0], f.Snapshot())
	if err != nil || saved.Validate(b, other) != nil || !reflect.DeepEqual(saved, s) {
		t.Fatal("restore", err)
	}
	for i := len(f.Tiles(b)); i < len(b.Tiles); i++ {
		if i == 40 {
			for _, pair := range []struct {
				s *exploration.State
				f *fog.Fog
			}{{&s, f}, {&saved, other}} {
				if pair.s.Apply(b, pair.f, []byte(`{"mode":"random"}`)) != nil {
					t.Fatal("switch")
				}
			}
		}
		p, e := s.Complete(b, f)
		q, r := saved.Complete(b, other)
		if e != nil || r != nil || p != q || !reflect.DeepEqual(s, saved) {
			t.Fatal("diverged", i, p, q, e, r)
		}
	}
	rng := s.RNG
	if s.Ensure(b, f) || s.Target != nil || s.Validate(b, f) != nil || !reflect.DeepEqual(f.Snapshot(), other.Snapshot()) {
		t.Fatal("exhausted map")
	}
	if _, err := s.Complete(b, f); err != fog.ErrNotFrontier || rng != s.RNG {
		t.Fatal("unexpected advance")
	}
}
