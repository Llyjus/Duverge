package unittest

import (
	"context"
	"errors"
	"testing"
	"time"

	"gateway/internal/service/tcp/connection"
)

type disconnectNotifierFunc func(context.Context, string, string) error

func (f disconnectNotifierFunc) NotifyUserDisconnected(ctx context.Context, userID, sessionID string) error {
	return f(ctx, userID, sessionID)
}

func TestConnectionManagerAddGetAndRemove(t *testing.T) {
	manager := connection.NewConnectionManager()
	if _, ok := manager.Get("alice"); ok {
		t.Fatal("Get() found a session before Add()")
	}

	firstConn := newMemoryConn(nil)
	first := connection.NewSession(firstConn, time.Second)
	first.UserID = "alice"
	manager.Add(first)

	got, ok := manager.Get("alice")
	if !ok || got != first {
		t.Fatalf("Get() = (%p, %v), want (%p, true)", got, ok, first)
	}

	manager.Remove("alice", first)
	if _, ok := manager.Get("alice"); ok {
		t.Fatal("Get() found a session after removing the current session")
	}
	if firstConn.closeCount != 1 {
		t.Fatalf("current connection close count = %d, want 1", firstConn.closeCount)
	}
}

func TestConnectionManagerDoesNotRemoveReplacementWithStaleSession(t *testing.T) {
	manager := connection.NewConnectionManager()

	oldConn := newMemoryConn(nil)
	oldSession := connection.NewSession(oldConn, time.Second)
	oldSession.UserID = "alice"
	manager.Add(oldSession)

	currentConn := newMemoryConn(nil)
	currentSession := connection.NewSession(currentConn, time.Second)
	currentSession.UserID = "alice"
	manager.Add(currentSession)

	manager.Remove("alice", oldSession)

	got, ok := manager.Get("alice")
	if !ok || got != currentSession {
		t.Fatalf("Get() = (%p, %v), want replacement session (%p, true)", got, ok, currentSession)
	}
	if oldConn.closeCount != 0 || currentConn.closeCount != 0 {
		t.Fatalf("Remove(stale) closed connections: old=%d current=%d, want both 0", oldConn.closeCount, currentConn.closeCount)
	}
}

func TestConnectionManagerRemoveUnknownSessionIsNoop(t *testing.T) {
	manager := connection.NewConnectionManager()
	unregisteredConn := newMemoryConn(nil)
	unregistered := connection.NewSession(unregisteredConn, time.Second)
	unregistered.UserID = "alice"

	manager.Remove("alice", unregistered)

	if unregisteredConn.closeCount != 0 {
		t.Fatalf("unregistered connection close count = %d, want 0", unregisteredConn.closeCount)
	}
}

func TestConnectionManagerDisconnectUserRemovesAndClosesSession(t *testing.T) {
	manager := connection.NewConnectionManager()
	conn := newMemoryConn(nil)
	session := connection.NewSession(conn, time.Second)
	session.UserID = "logout-user"
	manager.Add(session)

	manager.DisconnectUser("logout-user")
	if _, ok := manager.Get("logout-user"); ok {
		t.Fatal("session still present after logout disconnect")
	}
	if conn.closeCount != 1 {
		t.Fatalf("connection close count=%d, want 1", conn.closeCount)
	}
}

func TestDisconnectHandlerCleansUpUnauthenticatedSessionWithoutNotification(t *testing.T) {
	manager := connection.NewConnectionManager()
	conn := newMemoryConn(nil)
	session := connection.NewSession(conn, time.Second)
	session.UserID = "alice"
	manager.Add(session)
	notified := false
	handler := connection.NewDisconnectHandler(manager, disconnectNotifierFunc(func(context.Context, string, string) error {
		notified = true
		return nil
	}), time.Second)

	handler.Handle(session)

	if _, ok := manager.Get(session.UserID); ok {
		t.Fatal("unauthenticated session remained in the manager")
	}
	if conn.closeCount != 1 {
		t.Fatalf("connection close count = %d, want 1", conn.closeCount)
	}
	if notified {
		t.Fatal("unauthenticated session triggered a disconnect notification")
	}
}

func TestDisconnectHandlerNotifiesAuthenticatedSessionOnlyOnce(t *testing.T) {
	manager := connection.NewConnectionManager()
	conn := newMemoryConn(nil)
	session := connection.NewSession(conn, time.Second)
	session.UserID = "alice"
	session.SessionID = "session-1"
	session.AuthStatus = true
	manager.Add(session)

	var calls int
	handler := connection.NewDisconnectHandler(manager, disconnectNotifierFunc(func(ctx context.Context, userID, sessionID string) error {
		calls++
		if userID != session.UserID || sessionID != session.SessionID {
			t.Errorf("notification identity = (%q, %q), want (%q, %q)", userID, sessionID, session.UserID, session.SessionID)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("notification context has no timeout deadline")
		}
		return nil
	}), time.Second)

	handler.Handle(session)
	handler.Handle(session)

	if calls != 1 {
		t.Fatalf("notification calls = %d, want 1", calls)
	}
	if conn.closeCount != 1 {
		t.Fatalf("connection close count = %d, want 1", conn.closeCount)
	}
	if _, ok := manager.Get(session.UserID); ok {
		t.Fatal("disconnected session remained in the manager")
	}
}

func TestDisconnectHandlerCleansUpWhenNotificationFails(t *testing.T) {
	manager := connection.NewConnectionManager()
	conn := newMemoryConn(nil)
	session := connection.NewSession(conn, time.Second)
	session.UserID = "alice"
	session.AuthStatus = true
	manager.Add(session)
	wantErr := errors.New("room unavailable")
	handler := connection.NewDisconnectHandler(manager, disconnectNotifierFunc(func(context.Context, string, string) error {
		return wantErr
	}), time.Second)

	handler.Handle(session)

	if conn.closeCount != 1 {
		t.Fatalf("connection close count = %d, want 1", conn.closeCount)
	}
	if _, ok := manager.Get(session.UserID); ok {
		t.Fatal("notification failure left the session in the manager")
	}
}

func TestDisconnectHandlerCleansUpWhenNotifierIsMissing(t *testing.T) {
	manager := connection.NewConnectionManager()
	conn := newMemoryConn(nil)
	session := connection.NewSession(conn, time.Second)
	session.UserID = "alice"
	session.AuthStatus = true
	manager.Add(session)
	handler := connection.NewDisconnectHandler(manager, nil, time.Second)

	handler.Handle(session)

	if conn.closeCount != 1 {
		t.Fatalf("connection close count = %d, want 1", conn.closeCount)
	}
	if _, ok := manager.Get(session.UserID); ok {
		t.Fatal("missing notifier left the session in the manager")
	}
}

func TestDisconnectHandlerDoesNotRemoveReplacementSession(t *testing.T) {
	manager := connection.NewConnectionManager()

	oldConn := newMemoryConn(nil)
	oldSession := connection.NewSession(oldConn, time.Second)
	oldSession.UserID = "alice"
	oldSession.AuthStatus = true
	manager.Add(oldSession)

	currentConn := newMemoryConn(nil)
	currentSession := connection.NewSession(currentConn, time.Second)
	currentSession.UserID = "alice"
	manager.Add(currentSession)
	handler := connection.NewDisconnectHandler(manager, nil, time.Second)

	handler.Handle(oldSession)

	got, ok := manager.Get("alice")
	if !ok || got != currentSession {
		t.Fatalf("Get() = (%p, %v), want replacement session (%p, true)", got, ok, currentSession)
	}
	if oldConn.closeCount != 1 || currentConn.closeCount != 0 {
		t.Fatalf("connection close counts = old:%d current:%d, want old:1 current:0", oldConn.closeCount, currentConn.closeCount)
	}
}

func TestSessionWriteMessageClosesOnDeadlineOrWriteFailure(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		conn := newMemoryConn(nil)
		session := connection.NewSession(conn, time.Second)
		if err := session.WriteMessage([]byte("ok")); err != nil {
			t.Fatalf("WriteMessage() error = %v", err)
		}
		if got, want := conn.writes.Bytes(), frame([]byte("ok")); string(got) != string(want) {
			t.Fatalf("written frame = %v, want %v", got, want)
		}
		if conn.closeCount != 0 {
			t.Fatalf("connection close count = %d, want 0", conn.closeCount)
		}
	})

	t.Run("deadline error closes connection", func(t *testing.T) {
		wantErr := errors.New("deadline rejected")
		conn := newMemoryConn(nil)
		conn.deadlineErr = wantErr
		session := connection.NewSession(conn, time.Second)
		if err := session.WriteMessage([]byte("body")); !errors.Is(err, wantErr) {
			t.Fatalf("WriteMessage() error = %v, want %v", err, wantErr)
		}
		if conn.closeCount != 1 {
			t.Fatalf("connection close count = %d, want 1", conn.closeCount)
		}
	})

	t.Run("write error closes connection", func(t *testing.T) {
		wantErr := errors.New("write rejected")
		conn := newMemoryConn(nil)
		conn.writeErr = wantErr
		session := connection.NewSession(conn, time.Second)
		if err := session.WriteMessage([]byte("body")); !errors.Is(err, wantErr) {
			t.Fatalf("WriteMessage() error = %v, want %v", err, wantErr)
		}
		if conn.closeCount != 1 {
			t.Fatalf("connection close count = %d, want 1", conn.closeCount)
		}
	})
}
