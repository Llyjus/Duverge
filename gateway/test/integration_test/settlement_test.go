package integrationtest

import (
	"encoding/json"
	"testing"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	pb "gateway/proto/game/gen"
)

func TestSettlementRouting(t *testing.T) {
	m := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(m, nil, c)
	a := openViewSocket(t, m, "a", false)
	b := openViewSocket(t, m, "b", true)
	d := openViewSocket(t, m, "d", true)
	outsider := openViewSocket(t, m, "other", true)
	d.session.QueueJoin([]byte("other"), "other", true)
	d.read(t)
	msg := &pb.Broadcast{InstanceId: "m", Topic: "gameSettlement", TargetUserIds: []string{"a", "b", "c", "d"}, Payload: []byte(`{"completion_id":"game-completion:m","game_mode":"duo","winner_team_id":1,"players":[{"user_id":"a","team_id":1,"rank":1},{"user_id":"b","team_id":1,"rank":1},{"user_id":"c","team_id":2,"rank":2},{"user_id":"d","team_id":2,"rank":2}],"eliminations":[{"user_id":"d"}]}`)}
	c.OnBroadcast(msg)
	c.OnBroadcast(msg)
	check := func(v viewSocket) {
		var got struct {
			Type string
			Data struct {
				Type     string
				Instance string `json:"instance_id"`
				State    json.RawMessage
			}
		}
		raw := v.read(t)
		if json.Unmarshal(raw, &got) != nil || got.Type != "game" || got.Data.Type != msg.Topic || got.Data.Instance != "m" || string(got.Data.State) != string(msg.Payload) {
			t.Fatalf("bad settlement %s", raw)
		}
		v.empty(t)
	}
	check(a)
	check(b)
	d.empty(t)
	outsider.empty(t)
	a.session.QueueJoin([]byte("again"), "m", true)
	a.read(t)
	late := openViewSocket(t, m, "c", false)
	c.OnBroadcast(msg)
	check(late)
	a.empty(t)
	b.empty(t)
}
