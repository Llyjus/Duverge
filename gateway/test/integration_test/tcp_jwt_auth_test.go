package integrationtest

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"gateway/internal/service/tcp/connection"
	tcphandler "gateway/internal/service/tcp/handler"
	"gateway/internal/service/tcp/protocol"
	"github.com/redis/go-redis/v9"
)

func TestTCPAuthenticationBindsVerifiedJWTIdentityAndDisconnectCleansUp(t *testing.T) {
	tokens := testJWTService(t)
	issued, err := tokens.Issue("jwt-user")
	if err != nil {
		t.Fatal(err)
	}
	manager := connection.NewConnectionManager()
	serverConn, clientConn := newTCPConnectionPair(t)
	session := connection.NewSession(serverConn, time.Second)
	redisClient := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", MaxRetries: -1,
		DialTimeout: 10 * time.Millisecond, ReadTimeout: 10 * time.Millisecond, WriteTimeout: 10 * time.Millisecond,
	})
	t.Cleanup(func() { _ = redisClient.Close() })
	request, _ := json.Marshal(map[string]any{
		"version": "1.0", "request_id": "auth-1", "type": "auth",
		"data": map[string]string{"token": issued.Value, "userId": "attacker"},
	})
	disconnect := connection.NewDisconnectHandler(manager, nil, time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tcphandler.HandleConnection(session, manager, redisClient, connection.Timeouts{
			Unauthenticated: time.Second, Idle: time.Second, Operation: time.Second, Write: time.Second,
		}, disconnect, tokens)
	}()
	if err := connection.WriteMessage(clientConn, request); err != nil {
		t.Fatalf("send TCP auth frame: %v", err)
	}
	clientConn.SetDeadline(time.Now().Add(2 * time.Second))
	response, err := connection.ReadMessage(clientConn)
	if err != nil {
		t.Fatalf("read TCP auth response: %v", err)
	}
	var packet protocol.Packet
	if err := json.Unmarshal(response, &packet); err != nil || !packet.Success {
		t.Fatalf("TCP auth packet = (%+v,%v), want success", packet, err)
	}
	if !session.AuthStatus || session.UserID != "jwt-user" || session.JWTID == "" || session.JWTID == issued.Value || session.SessionID != "" {
		t.Fatalf("session identity = (authenticated=%v, user=%q, loginSession=%q, jti=%q), want verified subject, separate JTI and legacy sessionless auth", session.AuthStatus, session.UserID, session.SessionID, session.JWTID)
	}
	if registered, ok := manager.Get("jwt-user"); !ok || registered != session {
		t.Fatal("authenticated session was not registered under verified JWT subject")
	}

	clientConn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("TCP handler did not return after client disconnect")
	}
	if _, ok := manager.Get("jwt-user"); ok {
		t.Fatal("disconnected session remains registered")
	}

	invalidServerConn, invalidClientConn := newTCPConnectionPair(t)
	invalid := connection.NewSession(invalidServerConn, time.Second)
	badRequest, _ := json.Marshal(map[string]any{
		"version": "1.0", "request_id": "auth-2", "type": "auth",
		"data": map[string]string{"token": issued.Value + "tampered", "userId": "jwt-user"},
	})
	invalidDone := make(chan struct{})
	go func() {
		defer close(invalidDone)
		tcphandler.HandleConnection(invalid, manager, redisClient, connection.Timeouts{
			Unauthenticated: time.Second, Idle: time.Second, Operation: time.Second, Write: time.Second,
		}, connection.NewDisconnectHandler(manager, nil, time.Second), tokens)
	}()
	if err := connection.WriteMessage(invalidClientConn, badRequest); err != nil {
		t.Fatalf("send invalid JWT frame: %v", err)
	}
	invalidClientConn.SetDeadline(time.Now().Add(2 * time.Second))
	response, err = connection.ReadMessage(invalidClientConn)
	if err != nil {
		t.Fatalf("read invalid JWT response: %v", err)
	}
	if err := json.Unmarshal(response, &packet); err != nil || packet.Success || packet.Data == nil {
		t.Fatalf("invalid JWT response = (%+v,%v), want authentication error packet", packet, err)
	}
	select {
	case <-invalidDone:
	case <-time.After(2 * time.Second):
		t.Fatal("TCP handler did not close after invalid JWT")
	}
	if invalid.AuthStatus || invalid.UserID != "" {
		t.Fatalf("invalid JWT established identity: authenticated=%v user=%q", invalid.AuthStatus, invalid.UserID)
	}
}

func newTCPConnectionPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()
	client, err := net.DialTimeout("tcp", listener.Addr().String(), 2*time.Second)
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	var server net.Conn
	select {
	case server = <-accepted:
	case err := <-acceptErr:
		_ = client.Close()
		_ = listener.Close()
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		_ = client.Close()
		_ = listener.Close()
		t.Fatal("TCP listener did not accept test connection")
	}
	_ = listener.Close()
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	return server, client
}
