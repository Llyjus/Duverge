package game

import (
	"strings"
	"testing"

	pb "gateway/proto/game/gen"
)

func TestSettlementValidation(t *testing.T) {
	const payload = `{"completion_id":"game-completion:m","game_mode":"solo","winner_team_id":1,"players":[{"user_id":"a","team_id":1,"rank":1},{"user_id":"b","team_id":2,"rank":2},{"user_id":"c","team_id":3,"rank":3},{"user_id":"d","team_id":4,"rank":4}],"eliminations":[]}`
	b := &pb.Broadcast{InstanceId: "m", TargetUserIds: []string{"d", "a", "b", "c"}, Payload: []byte(payload)}
	if !validSettlement(b) {
		t.Fatal("valid solo settlement rejected")
	}
	for _, ids := range [][]string{nil, {"a", "b", "c"}, {"a", "b", "c", "c"}, {"a", "b", "c", "x"}} {
		b.TargetUserIds = ids
		if validSettlement(b) {
			t.Errorf("accepted %v", ids)
		}
	}
	b.TargetUserIds = []string{"a", "b", "c", "d"}
	b.ToAllPlayers = true
	if validSettlement(b) {
		t.Fatal("accepted public settlement")
	}
	b.ToAllPlayers = false
	for from, to := range map[string]string{"completion:m": "completion:x", "solo": "other", `"d"`: `"c"`, "[]": "null", `"rank":1`: `"rank":0`, "{": "!"} {
		b.Payload = []byte(strings.Replace(payload, from, to, 1))
		if validSettlement(b) {
			t.Errorf("accepted %s", b.Payload)
		}
	}
}

func TestShortSoloSettlement(t *testing.T) {
	b := &pb.Broadcast{InstanceId: "m", TargetUserIds: []string{"a", "b"}, Payload: []byte(`{"completion_id":"game-completion:m","game_mode":"solo","winner_team_id":1,"players":[{"user_id":"a","team_id":1,"rank":1},{"user_id":"b","team_id":2,"rank":2}],"eliminations":[]}`)}
	if !validSettlement(b) {
		t.Fatal("two-player settlement rejected")
	}
	b.Payload = []byte(strings.Replace(string(b.Payload), "solo", "duo", 1))
	if validSettlement(b) {
		t.Fatal("short duo accepted")
	}
}
