package integrationtest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/auth"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	"gateway/internal/service/tcp/handler"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// Run Game as a separate process, as the two modules generate the same protobuf package.
func launchGame(t *testing.T) string { return launchTimedGame(t, "60s") }
func launchTimedGame(t *testing.T, duration string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("requires sibling game module")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "game")
	build := exec.Command("go", "build", "-o", bin, "./cmd/game")
	build.Dir = "../../../game"
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	config := filepath.Join(dir, "game.yaml")
	contents := fmt.Sprintf("server:\n  grpc:\n    host: 127.0.0.1\n    port: %d\n", l.Addr().(*net.TCPAddr).Port)
	l.Close()
	if err := os.WriteFile(config, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	certs := filepath.Join(dir, "tls")
	issue := exec.Command("python3", "-B", "-c", "from service_certs import generate, Path; import sys; generate(Path(sys.argv[1]))", certs)
	issue.Dir = "../../../scripts"
	if out, err := issue.CombinedOutput(); err != nil {
		t.Fatalf("issue certificates: %v %s", err, out)
	}
	t.Setenv("TEST_TLS_GAME", addr)
	t.Setenv("SERVICE_TLS_DIR", filepath.Join(certs, "gateway"))
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "SERVICE_TLS_DIR="+filepath.Join(certs, "game"), "GAME_CONFIG="+config, "GAME_MATCH_DURATION="+duration)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for n := 0; n < 100; n++ {
		if c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond); e == nil {
			c.Close()
			return addr
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("Game did not start")
	return ""
}

type gamePacket struct {
	Type    string
	Success bool
	Request string `json:"request_id"`
	Data    struct {
		Type     string
		Accepted bool
		State    struct {
			Revision int
			Players  map[string]struct{ X, Y, Sequence int }
		}
	}
}

func TestPlayerStream(t *testing.T) {
	addr := launchGame(t)
	db := miniredis.RunT(t)
	store := redis.NewClient(&redis.Options{Addr: db.Addr()})
	t.Cleanup(func() { store.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	games, e := gameclient.NewClient(addr, "gateway-test", &startRoom{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer games.Close()
	manager := connection.NewConnectionManager()
	tcpgame.Bind(manager, store, games)
	go games.Run(ctx)
	if e := games.StartInstance(ctx, "r", "match"); e != nil {
		t.Fatal(e)
	}
	db.Set("room:r", `{"status":"in_game","gameInstanceId":"match","userIds":["a","b"]}`)
	tokens, e := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "gw", Audience: "test", TTL: time.Minute, Algorithm: "HS256"})
	if e != nil {
		t.Fatal(e)
	}
	read := func(c net.Conn) gamePacket {
		t.Helper()
		body, err := connection.ReadMessage(c)
		if err != nil {
			t.Fatal(err)
		}
		var p gamePacket
		if json.Unmarshal(body, &p) != nil {
			t.Fatal(string(body))
		}
		return p
	}
	send := func(c net.Conn, msg string) {
		t.Helper()
		if err := connection.WriteMessage(c, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	login := func(user string) net.Conn {
		t.Helper()
		client, server := net.Pipe()
		client.SetDeadline(time.Now().Add(10 * time.Second))
		done := make(chan struct{})
		go func() {
			defer close(done)
			handler.HandleConnection(connection.NewSession(server, time.Second), manager, store, connection.Timeouts{Idle: 10 * time.Second, Operation: 3 * time.Second, Unauthenticated: 3 * time.Second}, connection.NewDisconnectHandler(manager, nil, time.Second), tokens)
		}()
		t.Cleanup(func() { client.Close(); <-done })
		tok, err := tokens.Issue(user)
		if err != nil {
			t.Fatal(err)
		}
		send(client, fmt.Sprintf(`{"version":"1.0","type":"auth","data":{"token":%q}}`, tok.Value))
		if !read(client).Success {
			t.Fatal("auth failed")
		}
		return client
	}
	a, b, other := login("a"), login("b"), login("other")
	join := `{"version":"1.0","request_id":"j","type":"game","data":{"type":"playerJoin","room_id":"r","instance_id":"match","user_id":"a"}}`
	move := `{"version":"1.0","request_id":"m","type":"game","data":{"type":"playerAction","instance_id":"match","room_id":"r","user_id":"b","action_type":"move","sequence":1,"payload":{"dx":1,"dy":-1}}}`
	send(other, join)
	if p := read(other); p.Type != "response" || p.Success {
		t.Fatal("outsider accepted", p)
	}
	send(b, move)
	if p := read(b); p.Type != "response" || p.Success {
		t.Fatal("action before join", p)
	}
	for n, c := range []net.Conn{a, b} {
		if n == 1 {
			send(c, strings.Replace(join, `"instance_id":"match",`, "", 1))
		} else {
			send(c, join)
		}
		if p := read(c); p.Request != "j" || p.Data.Type != "joinResponse" || !p.Data.Accepted || p.Data.State.Revision != n+1 {
			t.Fatal("join", p)
		}
		if p := read(c); p.Data.Type != "gameStateUpdate" || len(p.Data.State.Players) != n+1 {
			t.Fatal("snapshot", p)
		}
	}
	if p := read(a); p.Data.State.Revision != 2 {
		t.Fatal("join broadcast", p)
	}
	send(a, move)
	if p := read(a); p.Request != "m" || !p.Data.Accepted || p.Data.Type != "actionResponse" {
		t.Fatal("action", p)
	}
	for _, c := range []net.Conn{a, b} {
		p := read(c)
		player := p.Data.State.Players["a"]
		if p.Data.State.Revision != 3 || player.X != 1 || player.Y != -1 || player.Sequence != 1 || p.Data.State.Players["b"].X != 0 {
			t.Fatal("bad state", p)
		}
	}
	send(a, move)
	if p := read(a); p.Data.Type != "actionResponse" || p.Data.Accepted {
		t.Fatal("accepted replay", p)
	}
	send(b, move)
	if p := read(b); !p.Data.Accepted {
		t.Fatal(p)
	}
	for _, c := range []net.Conn{a, b} {
		if p := read(c); p.Data.State.Revision != 4 || p.Data.State.Players["b"].X != 1 {
			t.Fatal("bad second move", p)
		}
	}
	send(other, join)
	if p := read(other); p.Type != "response" || p.Success {
		t.Fatal("outsider received game data", p)
	}

	// A repeated join returns the authoritative snapshot without resetting sequence.
	send(a, join)
	if p := read(a); !p.Data.Accepted || p.Data.State.Revision != 4 || p.Data.State.Players["a"].Sequence != 1 {
		t.Fatal("rejoin lost state", p)
	}
	if p := read(a); p.Data.State.Revision != 4 {
		t.Fatal(p)
	}
	if e := games.StartInstance(ctx, "s", "second"); e != nil {
		t.Fatal(e)
	}
	db.Set("room:s", `{"status":"in_game","gameInstanceId":"second","userIds":["other"]}`)
	second := strings.NewReplacer(`"r"`, `"s"`, `"match"`, `"second"`)
	send(other, second.Replace(join))
	if p := read(other); !p.Data.Accepted || len(p.Data.State.Players) != 1 {
		t.Fatal("second join", p)
	}
	if p := read(other); p.Data.State.Revision != 1 {
		t.Fatal(p)
	}
	send(other, second.Replace(move))
	if p := read(other); !p.Data.Accepted {
		t.Fatal(p)
	}
	if p := read(other); p.Data.State.Revision != 2 || len(p.Data.State.Players) != 1 {
		t.Fatal(p)
	}
	// A leaked snapshot would arrive before these correlated responses.
	for _, c := range []net.Conn{a, b} {
		send(c, move)
		if p := read(c); p.Data.Type != "actionResponse" || p.Data.Accepted {
			t.Fatal("cross-instance message", p)
		}
	}
}
