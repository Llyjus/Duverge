package integrationtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	pb "gateway/proto/game/gen"
)

func TestPhase4BMapRouting(t *testing.T) {
	manager := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(manager, nil, c)
	a := openViewSocket(t, manager, "a", true)
	b := openViewSocket(t, manager, "b", true)
	old := openViewSocket(t, manager, "legacy", false)
	push := func(kind, user, viewer string, base, rev int, fields string) {
		c.OnBroadcast(&pb.Broadcast{InstanceId: "m", Topic: kind, TargetUserIds: []string{user}, Payload: []byte(fmt.Sprintf(`{"viewer_id":%q,"base_revision":%d,"revision":%d,%s}`, viewer, base, rev, fields))})
	}
	const tiles = `"tiles":[{"x":0,"y":0,"knowledge":"scouted"}]`
	push("mapSnapshot", "a", "b", 0, 1, tiles)
	push("mapSnapshot", "legacy", "legacy", 0, 1, tiles)
	push("mapUpdate", "a", "a", 1, 2, tiles)
	push("mapSnapshot", "a", "a", 0, 1, `"tiles":[]`)
	a.empty(t)
	old.empty(t)
	a.session.QueueView("m", "a", 32, [][]byte{[]byte("inventory")})
	push("mapSnapshot", "a", "a", 0, 1, tiles)
	push("mapUpdate", "a", "a", 1, 5, tiles)
	push("mapUpdate", "a", "a", 1, 6, tiles)
	push("mapSnapshot", "a", "a", 0, 1, tiles)
	push("fogUpdate", "a", "a", 5, 6, `"hidden":[{"x":0,"y":1}]`)
	for _, want := range []string{"inventory", "mapSnapshot", "mapUpdate", "fogUpdate"} {
		if got := a.read(t); !bytes.Contains(got, []byte(want)) {
			t.Fatalf("expected %s, got %s", want, got)
		}
	}
	a.empty(t)
	b.empty(t)
	a.session.QueueJoin([]byte("resume"), "m", true)
	if string(a.read(t)) != "resume" {
		t.Fatal("resume")
	}
	big := `"tiles":[` + strings.Repeat(`{"x":0,"y":1,"terrain":"plains","knowledge":"scouted"},`, 1600) + `{"x":1,"y":0}]`
	push("mapSnapshot", "a", "a", 0, 6, big)
	var data bytes.Buffer
	for n := 0; ; n++ {
		var msg struct {
			Data struct {
				Type  string
				State struct {
					Data                   []byte
					Index, Total, Revision int
					Viewer                 string `json:"viewer_id"`
				}
			}
		}
		if err := json.Unmarshal(a.read(t), &msg); err != nil {
			t.Fatal(err)
		}
		part := msg.Data.State
		if msg.Data.Type != "mapSnapshotPart" || part.Viewer != "a" || part.Revision != 6 || part.Index != n || part.Total < 2 {
			t.Fatal("bad part")
		}
		data.Write(part.Data)
		if n+1 == part.Total {
			break
		}
	}
	if !json.Valid(data.Bytes()) || !strings.Contains(data.String(), big) {
		t.Fatal("bad snapshot reconstruction")
	}
	b.empty(t)
}
