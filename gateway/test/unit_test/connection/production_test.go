package connection_test

import (
	"gateway/internal/service/tcp/connection"
	"net"
	"testing"
	"time"
)

func TestProductionRevision(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	client.SetReadDeadline(time.Now().Add(2 * time.Second))
	s := connection.NewSession(server, time.Second)
	push := func(instance string, rev uint64, value string) {
		s.QueueProduction(instance, rev, [][]byte{[]byte(value)})
	}
	s.QueueJoin([]byte("join"), "m", true)
	s.QueueSurvival("m", 8, [][]byte{[]byte("survival")})
	push("other", 10, "wrong match")
	s.QueueProduction("m", 9, nil)
	push("m", 8, "assigned")
	push("m", 8, "duplicate")
	push("m", 7, "stale")
	push("m", 9, "recalled")
	s.QueueJoin([]byte("resume"), "m", true)
	push("m", 9, "snapshot")
	s.QueueJoin([]byte("legacy"), "m", false)
	push("m", 10, "private")
	s.QueueGame([]byte("done"), "m", 0)
	for _, want := range []string{"join", "survival", "assigned", "recalled", "resume", "snapshot", "legacy", "done"} {
		body, err := connection.ReadMessage(client)
		if err != nil || string(body) != want {
			t.Fatalf("want %s, got %q (%v)", want, body, err)
		}
	}
}
