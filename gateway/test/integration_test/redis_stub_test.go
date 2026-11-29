package integrationtest

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
)

func startTestRedis(t *testing.T) string {
	return startTestRedisFailingCommand(t, "", "")
}

func startTestRedisFailingCommand(t *testing.T, command, key string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	values := make(map[string]string)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveTestRedisConnection(conn, &mu, values, command, key)
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return listener.Addr().String()
}

func newTestRedisClient(addr string) *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:            addr,
		Protocol:        2,
		DisableIdentity: true,
		MaxRetries:      -1,
	})
}

func serveTestRedisConnection(conn net.Conn, mu *sync.Mutex, values map[string]string, failCommand, failKey string) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		command, err := readRESPCommand(reader)
		if err != nil {
			return
		}
		if len(command) == 0 {
			_, _ = fmt.Fprint(conn, "-ERR empty command\r\n")
			continue
		}
		if strings.EqualFold(command[0], failCommand) && len(command) > 1 && command[1] == failKey {
			_, _ = fmt.Fprint(conn, "-ERR injected command failure\r\n")
			continue
		}
		switch strings.ToUpper(command[0]) {
		case "PING":
			_, _ = fmt.Fprint(conn, "+PONG\r\n")
		case "SET":
			if len(command) < 3 {
				_, _ = fmt.Fprint(conn, "-ERR wrong number of arguments for SET\r\n")
				continue
			}
			mu.Lock()
			_, exists := values[command[1]]
			nx := containsRESPOption(command[3:], "NX")
			if !nx || !exists {
				values[command[1]] = command[2]
				mu.Unlock()
				_, _ = fmt.Fprint(conn, "+OK\r\n")
			} else {
				mu.Unlock()
				_, _ = fmt.Fprint(conn, "$-1\r\n")
			}
		case "GET":
			if len(command) != 2 {
				_, _ = fmt.Fprint(conn, "-ERR wrong number of arguments for GET\r\n")
				continue
			}
			mu.Lock()
			value, exists := values[command[1]]
			mu.Unlock()
			if !exists {
				_, _ = fmt.Fprint(conn, "$-1\r\n")
				continue
			}
			_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(value), value)
		case "DEL":
			mu.Lock()
			deleted := 0
			for _, key := range command[1:] {
				if _, exists := values[key]; exists {
					delete(values, key)
					deleted++
				}
			}
			mu.Unlock()
			_, _ = fmt.Fprintf(conn, ":%d\r\n", deleted)
		case "EXPIRE":
			if len(command) < 2 {
				_, _ = fmt.Fprint(conn, "-ERR wrong number of arguments for EXPIRE\r\n")
				continue
			}
			mu.Lock()
			_, exists := values[command[1]]
			mu.Unlock()
			if exists {
				_, _ = fmt.Fprint(conn, ":1\r\n")
			} else {
				_, _ = fmt.Fprint(conn, ":0\r\n")
			}
		default:
			_, _ = fmt.Fprintf(conn, "-ERR unsupported command %q\r\n", command[0])
		}
	}
}

func containsRESPOption(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(value, want) {
			return true
		}
	}
	return false
}
