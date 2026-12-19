package integrationtest

import (
	"bytes"
	"fmt"
	"testing"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	pb "gateway/proto/game/gen"
)

func TestSpectatorRouting(t *testing.T) {
	m := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(m, nil, c)
	a := openViewSocket(t, m, "a", true)
	b := openViewSocket(t, m, "b", true)
	legacy := openViewSocket(t, m, "legacy", false)
	b.session.AuthStatus = true
	legacy.session.AuthStatus = true
	send := func(all bool, users []string, viewer string, rev int, watching, extra string) {
		c.OnBroadcast(&pb.Broadcast{InstanceId: "m", Topic: "spectatorUpdate", TargetUserIds: users, ToAllPlayers: all, Payload: []byte(fmt.Sprintf(`{"viewer_id":%q,"revision":%d,"watching_id":%q%s}`, viewer, rev, watching, extra))})
	}
	onlyA := []string{"a"}
	private := `,"view":{"gold":42},"map":{},"exploration":{},"survival":{},"production":{}`
	send(false, onlyA, "a", 1, "b", private)
	a.empty(t)
	a.session.AuthStatus = true
	send(false, []string{"legacy"}, "legacy", 1, "b", private)
	send(true, onlyA, "a", 1, "b", private)
	send(false, []string{"a", "b"}, "a", 1, "b", private)
	send(false, onlyA, "b", 1, "a", private)
	send(false, onlyA, "a", 0, "b", private)
	send(false, onlyA, "a", 1, "b", `,"target_id":""`)
	send(false, onlyA, "a", 1, "", private)
	a.empty(t)
	for i, id := range []string{"b", "c", ""} {
		extra := private
		if id == "" {
			extra = ""
		}
		send(false, onlyA, "a", i+1, id, extra)
		got := a.read(t)
		if !bytes.Contains(got, []byte(`"spectatorUpdate"`)) || !bytes.Contains(got, []byte(fmt.Sprintf(`"watching_id":%q`, id))) || bytes.Contains(got, []byte("gold")) != (id != "") {
			t.Fatalf("bad spectator frame %s", got)
		}
	}
	send(false, onlyA, "a", 2, "c", private)
	a.empty(t)
	b.empty(t)
	legacy.empty(t)
}
