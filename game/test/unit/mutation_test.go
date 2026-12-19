package instance_test

import (
	"errors"
	"game/internal/economy"
	"game/internal/technology"
	"reflect"
	"testing"
	"time"
)

type mutationFunc func(string, int) (string, error)

func (f mutationFunc) Mutation(user string, ordinal int) (string, error) {
	return f(user, ordinal)
}

func TestTechnologyMutation(t *testing.T) {
	at := time.Unix(100, 0)
	stock := economy.Inventory{7, 180, 75, 1, 1, 1, 2}
	var s technology.State
	for i, material := range []string{"", "tier1_core", "tier2_core", "tier3_core"} {
		var err error
		s, stock, err = s.Advance(stock, i+1, material, at)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(s.Mutations) != 0 || stock != (economy.Inventory{7, 0, 0, 0, 0, 0, 2}) {
		t.Fatal("upgrade consumed saved stones or triggered mutation")
	}
	for i, effect := range []string{"alpha", "beta"} {
		when := at.Add(time.Duration(i+1) * time.Second)
		next, remaining, err := s.Mutate("player", stock, when, mutationFunc(func(user string, ordinal int) (string, error) {
			if user != "player" || ordinal != i+1 {
				t.Fatalf("unexpected provider arguments %q %d", user, ordinal)
			}
			return effect, nil
		}))
		want := stock
		want[economy.ManaStone-1]--
		if err != nil || remaining != want || !next.Valid() || next.Level != 4 || !reflect.DeepEqual(next.History, s.History) || len(next.Mutations) != i+1 || next.Mutations[i] != (technology.Mutation{Effect: effect, At: when}) {
			t.Fatalf("mutation %d: %+v %v %v", i, next, remaining, err)
		}
		if i == 1 {
			next.Mutations[0].Effect = ""
			next.History[0].Level = 0
			if !s.Valid() || s.Mutations[0].Effect != "alpha" {
				t.Fatal("mutation shares history")
			}
		}
		s, stock = next, remaining
	}
}

func TestTechnologyMutationRejected(t *testing.T) {
	at := time.Unix(100, 0)
	s := technology.State{Level: 4, History: []technology.Upgrade{
		{Level: 1, At: at}, {Level: 2, Material: "tier1_core", At: at}, {Level: 3, Material: "tier2_core", At: at}, {Level: 4, Material: "tier3_core", At: at},
	}}
	stone := economy.Inventory{6: 1}
	unexpected := mutationFunc(func(string, int) (string, error) { t.Fatal("provider called before validation"); return "", nil })
	check := func(state technology.State, stock economy.Inventory, when time.Time, provider technology.MutationProvider) {
		t.Helper()
		before := state.Clone()
		got, remaining, err := state.Mutate("player", stock, when, provider)
		if err == nil || remaining != stock || !reflect.DeepEqual(got, before) || !reflect.DeepEqual(state, before) {
			t.Fatalf("expected atomic failure: %+v %v %v", got, remaining, err)
		}
	}
	check(s, stone, at, nil)
	check(s, economy.Inventory{}, at, unexpected)
	check(s, stone, at.Add(-time.Second), unexpected)
	check(s, stone, at, mutationFunc(func(string, int) (string, error) { return "", errors.New("unavailable") }))
	check(s, stone, at, mutationFunc(func(string, int) (string, error) { return "", nil }))
	low := technology.State{Level: 3, History: s.History[:3]}
	check(low, stone, at, unexpected)
	low.Mutations = []technology.Mutation{{Effect: "alpha", At: at}}
	if low.Valid() {
		t.Fatal("accepted level-three mutation")
	}
	s.Mutations = []technology.Mutation{{Effect: "alpha", At: at.Add(time.Second)}}
	check(s, stone, at, unexpected)
	s.Mutations = append(s.Mutations, technology.Mutation{Effect: "beta", At: at})
	if s.Valid() {
		t.Fatal("accepted unordered mutations")
	}
}
