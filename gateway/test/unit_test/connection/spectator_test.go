package connection_test

import (
	"gateway/internal/service/tcp/connection"
	"net"
	"testing"
	"time"
)

func TestSpectatorRevision(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	client.SetReadDeadline(time.Now().Add(2 * time.Second))
	s := connection.NewSession(server, time.Second)
	push := func(instance string, rev uint64, value string) {
		s.QueueSpectator(instance, rev, [][]byte{[]byte(value)})
	}
	s.QueueJoin([]byte("join"), "m", true)
	s.QueueProduction("m", 8, [][]byte{[]byte("production")})
	push("other", 10, "wrong match")
	s.QueueSpectator("m", 9, nil)
	push("m", 8, "watch")
	push("m", 8, "duplicate")
	push("m", 7, "stale")
	push("m", 9, "stop")
	s.QueueJoin([]byte("resume"), "m", true)
	push("m", 9, "snapshot")
	s.QueueJoin([]byte("legacy"), "m", false)
	push("m", 10, "private")
	s.QueueGame([]byte("done"), "m", 0)
	for _, want := range []string{"join", "production", "watch", "stop", "resume", "snapshot", "legacy", "done"} {
		body, err := connection.ReadMessage(client)
		if err != nil || string(body) != want {
			t.Fatalf("want %s, got %q (%v)", want, body, err)
		}
	}
}
