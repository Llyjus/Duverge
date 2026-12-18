package unittest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"gateway/internal/service/tcp/connection"
	tcpHandler "gateway/internal/service/tcp/handler"
	"gateway/internal/service/tcp/protocol"
)

type chunkConn struct {
	*memoryConn
	maxRead int
}

func (c chunkConn) Read(p []byte) (int, error) {
	if len(p) > c.maxRead {
		p = p[:c.maxRead]
	}
	return c.memoryConn.Read(p)
}

func TestDecodeMessageReadsSplitFrameAndDecodesJSON(t *testing.T) {
	input := frame([]byte(`{"version":"1.0","request_id":"r1","type":"heartbeat","data":{}}`))
	conn := chunkConn{memoryConn: newMemoryConn(input), maxRead: 2}

	msg, err := tcpHandler.DecodeMessage(conn)
	if err != nil {
		t.Fatalf("DecodeMessage() error = %v", err)
	}
	if msg.Version != protocol.Version || msg.RequestID != "r1" || msg.Type != "heartbeat" {
		t.Fatalf("decoded message = %#v", msg)
	}
}

func TestDecodeMessageDistinguishesInvalidJSON(t *testing.T) {
	_, err := tcpHandler.DecodeMessage(newMemoryConn(frame([]byte(`{"version":`))))
	if !errors.Is(err, tcpHandler.ErrInvalidJSON) {
		t.Fatalf("DecodeMessage() error = %v, want ErrInvalidJSON", err)
	}
}

func TestValidateMessageRejectsUnsupportedVersionWithExistingError(t *testing.T) {
	validationErr := tcpHandler.ValidateMessage(protocol.Message{Version: "2.0", Type: "heartbeat"})
	if validationErr == nil {
		t.Fatal("ValidateMessage() error = nil, want version error")
	}
	if validationErr.Code != protocol.ErrCodeVersionMismatch || validationErr.Detail != "不支持的消息版本" || !validationErr.Close {
		t.Fatalf("validation error = %#v", validationErr)
	}
}

type authenticatorFake struct {
	userID   string
	err      error
	called   int
	hasLimit bool
}

func (a *authenticatorFake) Authenticate(ctx context.Context, session *connection.Session, _ []byte) error {
	a.called++
	_, a.hasLimit = ctx.Deadline()
	if a.err != nil {
		return a.err
	}
	session.UserID = a.userID
	session.SessionID = "session-for-" + a.userID
	session.AuthStatus = true
	return nil
}

type dispatcherFake struct {
	calls   int
	userID  string
	typeVal string
	result  tcpHandler.DispatchResult
}

func (d *dispatcherFake) Dispatch(_ context.Context, session *connection.Session, msg protocol.Message) tcpHandler.DispatchResult {
	d.calls++
	d.userID = session.UserID
	d.typeVal = msg.Type
	return d.result
}

func TestProcessorRejectsUnauthenticatedAndInvalidAuthMessages(t *testing.T) {
	t.Run("business message before auth", func(t *testing.T) {
		conn := newMemoryConn(nil)
		session := connection.NewSession(conn, time.Second)
		auth := &authenticatorFake{}
		dispatcher := &dispatcherFake{}
		processor := tcpHandler.NewProcessor(session, auth, dispatcher, time.Second)

		if !processor.Process(protocol.Message{Version: protocol.Version, Type: "chat"}) {
			t.Fatal("unauthenticated business message unexpectedly closed the connection")
		}
		packet := readResponsePackets(t, conn)[0]
		assertErrorPacket(t, packet, protocol.ErrCodeUnauthenticated, "请先进行身份验证")
		if auth.called != 0 || dispatcher.calls != 0 {
			t.Fatalf("auth calls=%d dispatcher calls=%d, want neither called", auth.called, dispatcher.calls)
		}
	})

	t.Run("invalid auth", func(t *testing.T) {
		conn := newMemoryConn(nil)
		session := connection.NewSession(conn, time.Second)
		auth := &authenticatorFake{err: protocol.ErrAuthenticationFailed}
		processor := tcpHandler.NewProcessor(session, auth, &dispatcherFake{}, time.Second)

		if processor.Process(protocol.Message{Version: protocol.Version, Type: "auth"}) {
			t.Fatal("failed authentication should close the connection")
		}
		packet := readResponsePackets(t, conn)[0]
		assertErrorPacket(t, packet, protocol.ErrCodeAuthentication, "身份验证失败")
		if session.AuthStatus || auth.called != 1 || !auth.hasLimit {
			t.Fatalf("auth state=%v, calls=%d, deadline=%v", session.AuthStatus, auth.called, auth.hasLimit)
		}
	})
}

func TestProcessorPreservesAuthStateAcrossMessagesAndDispatchesByConnection(t *testing.T) {
	connA := newMemoryConn(nil)
	sessionA := connection.NewSession(connA, time.Second)
	authA := &authenticatorFake{userID: "alice"}
	dispatchA := &dispatcherFake{result: tcpHandler.DispatchResult{Respond: true, Success: true}}
	processorA := tcpHandler.NewProcessor(sessionA, authA, dispatchA, time.Second)

	if !processorA.Process(protocol.Message{Version: protocol.Version, RequestID: "auth-id", Type: "auth"}) {
		t.Fatal("valid authentication closed the connection")
	}
	if !processorA.Process(protocol.Message{Version: protocol.Version, RequestID: "chat-id", Type: "chat"}) {
		t.Fatal("authenticated request closed the connection")
	}
	if !sessionA.AuthStatus || sessionA.UserID != "alice" || dispatchA.calls != 1 || dispatchA.userID != "alice" || dispatchA.typeVal != "chat" {
		t.Fatalf("session state=%+v, dispatch=%+v", sessionA, dispatchA)
	}
	packets := readResponsePackets(t, connA)
	if len(packets) != 2 || !packets[0].Success || !packets[1].Success {
		t.Fatalf("response packets = %#v, want two success packets", packets)
	}

	connB := newMemoryConn(nil)
	sessionB := connection.NewSession(connB, time.Second)
	dispatchB := &dispatcherFake{}
	processorB := tcpHandler.NewProcessor(sessionB, &authenticatorFake{userID: "bob"}, dispatchB, time.Second)
	if !processorB.Process(protocol.Message{Version: protocol.Version, Type: "heartbeat"}) {
		t.Fatal("unauthenticated second connection unexpectedly closed")
	}
	if sessionB.AuthStatus || sessionB.UserID != "" || dispatchB.calls != 0 || sessionA.UserID != "alice" {
		t.Fatalf("connection state leaked: sessionA=%+v sessionB=%+v dispatchB=%+v", sessionA, sessionB, dispatchB)
	}
}

func TestProcessorKeepsExistingProtocolErrorResponse(t *testing.T) {
	conn := newMemoryConn(nil)
	session := connection.NewSession(conn, time.Second)
	processor := tcpHandler.NewProcessor(session, &authenticatorFake{}, &dispatcherFake{}, time.Second)

	if processor.Process(protocol.Message{Version: "2.0", Type: "heartbeat"}) {
		t.Fatal("unsupported protocol version should close the connection")
	}
	packet := readResponsePackets(t, conn)[0]
	assertErrorPacket(t, packet, protocol.ErrCodeVersionMismatch, "不支持的消息版本")
}

func TestHandleConnectionProcessesMultipleFramesAndCleansUp(t *testing.T) {
	input := append(frame([]byte(`{"version":`)), frame([]byte(`{"version":"1.0","type":"unknown"}`))...)
	input = append(input, frame([]byte(`{"version":"1.0","type":"game"}`))...)
	conn := newMemoryConn(input)
	session := connection.NewSession(conn, time.Second)
	session.UserID = "alice"
	session.SessionID = "session-alice"
	session.AuthStatus = true
	manager := connection.NewConnectionManager()
	manager.Add(session)
	disconnect := connection.NewDisconnectHandler(manager, nil, time.Second)

	tcpHandler.HandleConnection(session, manager, nil, connection.Timeouts{
		Idle:      time.Second,
		Operation: time.Second,
		Write:     time.Second,
	}, disconnect)

	packets := readResponsePackets(t, conn)
	if len(packets) != 4 {
		t.Fatalf("response packet count = %d, want invalid JSON, unsupported type, unavailable game and EOF responses", len(packets))
	}
	assertErrorPacket(t, packets[0], protocol.ErrCodeInvalidMessage, "非法消息格式")
	assertErrorPacket(t, packets[1], protocol.ErrCodeInvalidMessage, "不支持的消息类型")
	assertErrorPacket(t, packets[2], protocol.ErrCodeInternal, "Game unavailable")
	assertErrorPacket(t, packets[3], protocol.ErrCodeServerClosed, "连接已关闭")
	if _, ok := manager.Get("alice"); ok {
		t.Fatal("connection cleanup did not remove session")
	}
}

func readResponsePackets(t *testing.T, conn *memoryConn) []protocol.Packet {
	t.Helper()
	reader := newMemoryConn(conn.writes.Bytes())
	var packets []protocol.Packet
	for {
		body, err := connection.ReadMessage(reader)
		if err != nil {
			break
		}
		var packet protocol.Packet
		if err := json.Unmarshal(body, &packet); err != nil {
			t.Fatalf("decode response packet: %v", err)
		}
		packets = append(packets, packet)
	}
	return packets
}

func assertErrorPacket(t *testing.T, packet protocol.Packet, code, detail string) {
	t.Helper()
	if packet.Version != protocol.Version || packet.Type != "response" || packet.Success {
		t.Fatalf("error packet header = %#v", packet)
	}
	var response protocol.ErrorResponse
	if err := json.Unmarshal(packet.Data, &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.ErrorCode != code || response.Detail != detail {
		t.Fatalf("error response = %#v, want code=%q detail=%q", response, code, detail)
	}
}

var _ net.Conn = chunkConn{}
