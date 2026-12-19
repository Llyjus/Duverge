package grpc

import (
	"context"
	"game/internal/economy"
	"game/internal/instance"
	"game/internal/technology"
	pb "game/proto/gateway/gen"
	"strings"
	"testing"
	"time"
)

type techEffects struct{}

func (techEffects) Mutation(string, int) (string, error) { return "secret-mutation", nil }
func (techEffects) SpecialTechnology(string, int, string, string) (string, error) {
	return "secret-special", nil
}

func TestTechnologyStream(t *testing.T) {
	m := instance.NewTimedManager(time.Hour, func(context.Context, string) error { return nil })
	defer m.StopAll(context.Background())
	h := NewGameHandler(nil, nil, m)
	i, err := m.CreateInstanceForRoom("i", "r")
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"a", "b"} {
		if _, err := i.Join("g", "r", user); err != nil {
			t.Fatal(err)
		}
	}
	i.RegisterTechnology(technology.Providers{Catalysts: techEffects{}, Mutations: techEffects{}})
	if err := i.GrantCatalyst("a", "secret-item", "secret-source"); err != nil {
		t.Fatal(err)
	}
	if err := i.ApplyResources("a", economy.Change{Resource: economy.OriginOre, Delta: 180}, economy.Change{Resource: economy.CrystalOre, Delta: 75}, economy.Change{Resource: economy.Tier1Core, Delta: 1}, economy.Change{Resource: economy.ManaStone, Delta: 5}); err != nil {
		t.Fatal(err)
	}
	var out []*pb.GameMessage
	s, err := h.completions.Register("g", func(msg *pb.GameMessage) error { out = append(out, msg); return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer h.completions.Unregister(s)
	act := func(seq uint64, kind, raw string, want bool) {
		t.Helper()
		out = nil
		a := &pb.PlayerAction{UserId: "a", InstanceId: "i", Sequence: seq, ActionType: kind, Payload: []byte(raw)}
		if err := h.player(s, &pb.GatewayMessage{Body: &pb.GatewayMessage_PlayerAction{PlayerAction: a}}); err != nil {
			t.Fatal(err)
		}
		if len(out) == 0 || out[0].GetActionResponse() == nil || out[0].GetActionResponse().Accepted != want {
			t.Fatalf("%s %s: %v", kind, raw, out)
		}
		if !want {
			if len(out) != 1 {
				t.Fatal("rejected action broadcast")
			}
			return
		}
		if len(out) != 2 || out[1].GetBroadcast().GetTopic() != "gameStateUpdate" {
			t.Fatal("missing snapshot")
		}
		b := out[1].GetBroadcast()
		if len(b.TargetUserIds) != 2 {
			t.Fatal("missing recipient")
		}
		for _, key := range []string{"secret-", "technolog", "catalyst", "mutation", "resources", "material", "mana_stone"} {
			if strings.Contains(string(b.Payload), key) {
				t.Fatalf("private data in public snapshot: %s", b.Payload)
			}
		}
	}
	const upgrade = "upgradeTechnology"
	act(1, upgrade, `{"level":1,"level":1}`, false)
	act(1, upgrade, `{"level":1,"catalyst_id":"secret-item"}`, true)
	act(1, upgrade, `{"level":1,"catalyst_id":"secret-item"}`, false)
	act(2, upgrade, `{"level":2}`, false)
	act(2, upgrade, `{"level":2,"material":"tier1_core"}`, true)
	act(3, upgrade, `{"level":3,"material":"mana_stone"}`, true)
	act(4, upgrade, `{"level":4,"material":"mana_stone"}`, true)
	act(5, "useManaStone", `{"effect":"fake"}`, false)
	act(5, "useManaStone", "{}", true)
	act(5, "useManaStone", "{}", false)
	state, ok := i.Technology("a")
	if !ok || state.Level != 4 || state.History[0].Special != "secret-special" || len(state.Mutations) != 1 || state.Mutations[0].Effect != "secret-mutation" {
		t.Fatal(state)
	}
}
