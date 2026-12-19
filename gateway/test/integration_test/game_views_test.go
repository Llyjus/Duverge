package integrationtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	"gateway/internal/service/tcp/protocol"
	pb "gateway/proto/game/gen"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type viewSocket struct {
	session *connection.Session
	peer    net.Conn
}

func openViewSocket(t *testing.T, manager *connection.ConnectionManager, user string, subscribe bool) viewSocket {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { peer.Close(); local.Close() })
	peer.SetDeadline(time.Now().Add(5 * time.Second))
	s := connection.NewSession(local, 3*time.Second)
	s.UserID = user
	manager.Add(s)
	s.QueueJoin([]byte("joined"), "m", subscribe)
	v := viewSocket{s, peer}
	if string(v.read(t)) != "joined" {
		t.Fatal("missing response")
	}
	return v
}
func (v viewSocket) read(t *testing.T) []byte {
	t.Helper()
	body, err := connection.ReadMessage(v.peer)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// A sentinel queued after the synchronous stream callback detects unintended
// delivery without relying on a socket timeout.
func (v viewSocket) empty(t *testing.T) {
	t.Helper()
	v.session.QueueGame([]byte("end"), "m", 0)
	if b := v.read(t); string(b) != "end" {
		t.Fatalf("unexpected push %.150s", b)
	}
}

func TestPrivateGameStream(t *testing.T) {
	setup := func(t *testing.T) (*gameclient.Client, viewSocket, viewSocket) {
		m := connection.NewConnectionManager()
		c := &gameclient.Client{}
		tcpgame.Bind(m, nil, c)
		return c, openViewSocket(t, m, "a", true), openViewSocket(t, m, "b", true)
	}
	push := func(viewer, target string, rev int, view string) *pb.Broadcast {
		topic := "privateStateUpdate"
		if viewer != target {
			topic = "playerViewUpdate"
		}
		return &pb.Broadcast{Topic: topic, TargetUserIds: []string{viewer}, InstanceId: "m", Payload: []byte(fmt.Sprintf(`{"revision":%d,"viewer_id":%q,"target_id":%q,"view":%s}`, rev, viewer, target, view))}
	}
	t.Run("only recipient sees private zero balance", func(t *testing.T) {
		c, a, b := setup(t)
		c.OnBroadcast(push("a", "a", 1, `{"resources":{"food":0}}`))
		if data := a.read(t); !bytes.Contains(data, []byte(`"food":0`)) || !bytes.Contains(data, []byte("privateStateUpdate")) {
			t.Fatal(string(data))
		}
		b.empty(t)
	})
	t.Run("mismatched and ambiguous destinations", func(t *testing.T) {
		c, a, b := setup(t)
		for _, users := range [][]string{nil, {"b"}, {"a", "b"}} {
			msg := push("a", "a", 2, "{}")
			msg.TargetUserIds = users
			c.OnBroadcast(msg)
		}
		for _, topic := range []string{"privateStateUpdate", "unknown"} {
			msg := push("a", "b", 3, "{}")
			msg.Topic = topic
			c.OnBroadcast(msg)
		}
		c.OnBroadcast(push("a", "a", 4, "null"))
		mixed := push("a", "a", 5, "{}")
		mixed.ToAllPlayers = true
		c.OnBroadcast(mixed)
		a.empty(t)
		b.empty(t)
	})
	t.Run("distinct revisions and explicit revocation", func(t *testing.T) {
		c, a, b := setup(t)
		a.session.QueueGame([]byte("public"), "m", 100)
		c.OnBroadcast(push("a", "a", 50, "{}"))
		c.OnBroadcast(push("a", "b", 2, `{"base_hp":10}`))
		c.OnBroadcast(push("a", "b", 3, "{}"))
		c.OnBroadcast(push("a", "b", 2, `{"base_hp":10}`))
		c.OnBroadcast(push("a", "b", 3, "{}"))
		c.OnBroadcast(push("a", "c", 1, "{}"))
		for _, want := range []string{"public", "privateStateUpdate", `"base_hp":10`, `"view":{}`, `"target_id":"c"`} {
			if got := a.read(t); !bytes.Contains(got, []byte(want)) {
				t.Fatalf("wanted %s, got %s", want, got)
			}
		}
		a.empty(t)
		b.empty(t)
	})
	t.Run("new instance and opt out", func(t *testing.T) {
		c, a, _ := setup(t)
		a.session.QueueJoin([]byte("new"), "next", false)
		a.read(t)
		msg := push("a", "a", 1, "{}")
		msg.InstanceId = "next"
		c.OnBroadcast(msg)
		a.empty(t)
		a.session.QueueJoin([]byte("resume"), "next", true)
		a.read(t)
		c.OnBroadcast(push("a", "a", 11, "{}"))
		c.OnBroadcast(msg)
		if data := a.read(t); !bytes.Contains(data, []byte(`"instance_id":"next"`)) {
			t.Fatal(string(data))
		}
		a.empty(t)
	})
	t.Run("legacy clients receive no private pushes", func(t *testing.T) {
		m := connection.NewConnectionManager()
		c := &gameclient.Client{}
		tcpgame.Bind(m, nil, c)
		a := openViewSocket(t, m, "a", false)
		c.OnBroadcast(push("a", "a", 1, "{}"))
		c.OnBroadcast(push("a", "b", 1, "{}"))
		a.empty(t)
	})
	t.Run("large multibyte view is complete and ordered", func(t *testing.T) {
		c, a, b := setup(t)
		msg := push("a", "b", 7, `{"characters":["`+strings.Repeat("测试", 17000)+`"]}`)
		c.OnBroadcast(msg)
		c.OnBroadcast(push("a", "b", 8, "{}"))
		var buf bytes.Buffer
		for n := 0; ; n++ {
			var v struct {
				Data struct {
					Type  string
					State struct {
						Data                   []byte
						Index, Total, Revision int
					}
				}
			}
			if err := json.Unmarshal(a.read(t), &v); err != nil {
				t.Fatal(err)
			}
			chunk := v.Data.State
			if v.Data.Type != "playerViewUpdatePart" || chunk.Index != n || chunk.Total < 2 || chunk.Revision != 7 {
				t.Fatal("incorrect part")
			}
			buf.Write(chunk.Data)
			if n+1 == chunk.Total {
				break
			}
		}
		if !bytes.Equal(buf.Bytes(), msg.Payload) {
			t.Fatal("corrupt payload")
		}
		if data := a.read(t); !bytes.Contains(data, []byte(`"revision":8`)) {
			t.Fatal(string(data))
		}
		a.empty(t)
		b.empty(t)
	})
}

// Exercise both modules with a real gRPC stream, including sequence sharing
// across movement, recruitment, water assignment and exploration, without depending on the order of async updates.
func TestRecruitmentStream(t *testing.T) {
	t.Setenv("GAME_RECRUITMENT_INTERVAL", "200ms")
	t.Setenv("GAME_RECRUITMENT_AMOUNT", "6")
	t.Setenv("GAME_INITIAL_FOOD", "151")
	t.Setenv("GAME_REDIS_ADDR", "")
	t.Setenv("GAME_STATE_MODE", "memory")
	addr := launchGame(t)
	db := miniredis.RunT(t)
	store := redis.NewClient(&redis.Options{Addr: db.Addr()})
	defer store.Close()
	client, err := gameclient.NewClient(addr, "views-test", &startRoom{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	m := connection.NewConnectionManager()
	tcpgame.Bind(m, store, client)
	go client.Run(ctx)
	if err := client.StartInstance(ctx, "r", "m"); err != nil {
		t.Fatal(err)
	}
	db.Set("room:r", `{"status":"in_game","gameInstanceId":"m","userIds":["a"]}`)
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(8 * time.Second))
	s := connection.NewSession(local, 3*time.Second)
	s.UserID = "a"
	m.Add(s)
	send := func(data string) {
		t.Helper()
		if err := m.Game(ctx, s, protocol.Message{Type: "game", Data: json.RawMessage(data)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Game(ctx, s, protocol.Message{Type: "game", Data: json.RawMessage(`{"type":"mapPreview","room_id":"other"}`)}); err == nil {
		t.Fatal("preview outside room")
	}
	for range 2 {
		send(`{"type":"mapPreview","room_id":"r"}`)
		body, err := connection.ReadMessage(peer)
		var preview struct {
			Data struct {
				Type     string
				Accepted bool
				State    map[string]string
			}
		}
		if err != nil || json.Unmarshal(body, &preview) != nil || preview.Data.Type != "mapPreviewResponse" || !preview.Data.Accepted || len(preview.Data.State) != 2 || preview.Data.State["map_theme"] == "" || preview.Data.State["map_theme_zh"] == "" || s.Joined("m") {
			t.Fatal(string(body), err)
		}
	}
	type response struct {
		Data struct {
			Sequence uint64
			Type     string
			Accepted bool
			State    struct {
				Viewer string `json:"viewer_id"`
				Water  struct {
					Status   string
					Deadline int64 `json:"deadline_unix_ms"`
				}
				Famine   struct{ Active *bool }
				Paused   bool
				Mode     string `json:"mode"`
				Due      int64  `json:"due_unix_ms"`
				Interval int64  `json:"interval_ms"`
				View     struct {
					Resources   struct{ Food int }
					Recruitment struct {
						Balance int
						Spent   int `json:"total_spent"`
					}
					Population struct{ Military int }
					Power      struct{ Military int }
				}
				Players map[string]struct{ Sequence int }
			}
		}
	}
	var last, scout response
	var waterDeadline int64
	waterSnapshots := 0
	readUntil := func(kind string) response {
		t.Helper()
		for {
			var msg response
			body, err := connection.ReadMessage(peer)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(body, &msg); err != nil {
				t.Fatal(err)
			}
			if msg.Data.Type == "survivalUpdate" {
				state := msg.Data.State
				if state.Viewer != "a" || state.Water.Status != "searching" || state.Water.Deadline <= 0 || state.Famine.Active == nil || *state.Famine.Active {
					t.Fatal("wrong survival view", string(body))
				}
				if waterDeadline != 0 && state.Water.Deadline != waterDeadline {
					t.Fatal("water deadline changed on reconnect")
				}
				waterDeadline = state.Water.Deadline
				waterSnapshots++
			}
			if msg.Data.Type == "explorationUpdate" {
				if msg.Data.State.Viewer != "a" || msg.Data.State.Interval != 10000 || msg.Data.State.Paused != (msg.Data.State.Due == 0) {
					t.Fatal("invalid scout push", msg)
				}
				scout = msg
			}
			if msg.Data.Type == "privateStateUpdate" {
				if msg.Data.State.Viewer != "a" || msg.Data.State.View.Resources.Food != 151 {
					t.Fatal("wrong private view", msg)
				}
				last = msg
			}
			if msg.Data.Type == kind {
				return msg
			}
		}
	}
	send(`{"type":"playerJoin","room_id":"r","private_updates":true}`)
	if !readUntil("joinResponse").Data.Accepted {
		t.Fatal("join denied")
	}
	if waterSnapshots == 0 {
		readUntil("survivalUpdate")
	}
	if scout.Data.Type == "" {
		readUntil("explorationUpdate")
	}
	if !scout.Data.State.Paused {
		t.Fatal("exploration should start paused")
	}
	for j, id := range []string{"military-1", "production-1", "exploration-1"} {
		send(fmt.Sprintf(`{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"recruit","sequence":%d,"payload":{"template_id":"%s","quantity":1}}`, j+1, id))
		if !readUntil("actionResponse").Data.Accepted {
			t.Fatal("opening recruit denied", id)
		}
	}
	for scout.Data.State.Paused {
		readUntil("explorationUpdate")
	}
	for last.Data.State.View.Recruitment.Balance < 6 {
		readUntil("privateStateUpdate")
	}
	send(`{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"move","sequence":4,"payload":{"dx":1}}`)
	if !readUntil("actionResponse").Data.Accepted {
		t.Fatal("move denied")
	}
	const recruit = `{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"recruit","sequence":5,"payload":{"profession":"military","cost":3,"quantity":2}}`
	send(recruit)
	if !readUntil("actionResponse").Data.Accepted {
		t.Fatal("recruit denied")
	}
	for last.Data.State.View.Recruitment.Spent == 0 {
		readUntil("privateStateUpdate")
	}
	v := last.Data.State.View
	if v.Recruitment.Spent != 6 || v.Population.Military != 3 || v.Power.Military != 5000 {
		t.Fatal("incorrect batch", v)
	}
	send(recruit)
	if readUntil("actionResponse").Data.Accepted {
		t.Fatal("replayed sequence accepted")
	}
	beforeReconnect := waterSnapshots
	send(`{"type":"playerReconnect","room_id":"r","instance_id":"m","private_updates":true}`)
	resumed := readUntil("reconnectResponse")
	if !resumed.Data.Accepted || resumed.Data.State.Players["a"].Sequence != 5 {
		t.Fatal(resumed)
	}
	if readUntil("privateStateUpdate").Data.State.View.Recruitment.Spent != 6 {
		t.Fatal("reconnect lost spending")
	}
	if waterSnapshots == beforeReconnect {
		readUntil("survivalUpdate")
	}
	send(`{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"assignWater","sequence":6,"payload":{"character_id":"2"}}`)
	if reply := readUntil("actionResponse"); reply.Data.Accepted || reply.Data.Sequence != 6 {
		t.Fatal("assignment without a water source", reply)
	}
	if scout.Data.State.Mode != "random" {
		t.Fatal("missing automatic exploration")
	}
	due := scout.Data.State.Due
	send(`{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"explore","sequence":6,"payload":{"mode":"manual","x":0,"y":0}}`)
	if readUntil("actionResponse").Data.Accepted {
		t.Fatal("accepted invalid target")
	}
	send(`{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"explore","sequence":6,"payload":{"mode":"directional","x":9999,"y":0}}`)
	if !readUntil("actionResponse").Data.Accepted {
		t.Fatal("rejected direction or consumed rejected sequence")
	}
	if scout.Data.State.Mode != "directional" {
		readUntil("explorationUpdate")
	}
	if scout.Data.State.Mode != "directional" || scout.Data.State.Due != due {
		t.Fatal("reset timer or lost direction")
	}

}
