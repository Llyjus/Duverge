package connection

import (
	"context"
	"gateway/internal/service/tcp/protocol"
	"hash/crc32"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
)

type IdentityResolver interface {
	ResolvePlayerID(ctx context.Context, account string) (string, error)
	ResolveAccountID(ctx context.Context, playerID string) (string, error)
}

type ConnectionManager struct {
	PersistPrivate func(ctx context.Context, id, from, to, kind, content string, at int64) error
	Identities     IdentityResolver
	ContactChat    func(context.Context, *Session, string, protocol.PrivateChatMessage) error
	Claim          func(context.Context, string, string) (string, string, error)
	claimLocks     [128]sync.Mutex
	Game           func(context.Context, *Session, protocol.Message) error
	mu             sync.RWMutex
	sessions       map[string]*Session
	gatewayID      string
	nextVersion    uint64
}

func NewConnectionManager(gatewayIDs ...string) *ConnectionManager {
	gatewayID := os.Getenv("GATEWAY_ID")
	if len(gatewayIDs) > 0 && gatewayIDs[0] != "" {
		gatewayID = gatewayIDs[0]
	}
	if gatewayID == "" {
		gatewayID = "gateway-local"
	}
	return &ConnectionManager{
		sessions:  make(map[string]*Session),
		gatewayID: gatewayID,
	}
}

func (cm *ConnectionManager) Add(session *Session) {
	cm.Replace(session)
}

// Replace atomically transfers the local account's active game connection to
// session, then closes the previous socket without holding the manager lock.
func (cm *ConnectionManager) Replace(session *Session) *Session {
	cm.mu.Lock()
	cm.nextVersion++
	session.OwnershipVersion = cm.nextVersion
	if session.ConnectionID == "" {
		session.ConnectionID = uuid.NewString()
	}
	if session.GatewayID == "" {
		session.GatewayID = cm.gatewayID
	}
	if session.ConnectedAt.IsZero() {
		session.ConnectedAt = time.Now().UTC()
	}
	previous := cm.sessions[session.UserID]
	cm.sessions[session.UserID] = session
	cm.mu.Unlock()
	if previous != nil && previous != session {
		_ = previous.Close()
	}
	return previous
}

func (cm *ConnectionManager) Remove(id string, expected *Session) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	// Check if the connection exists and matches the expected connection
	// If it doesn't match( maybe new connection ), we don't remove it
	session, ok := cm.sessions[id]
	if !ok || session != expected || session.ConnectionID != expected.ConnectionID || session.OwnershipVersion != expected.OwnershipVersion {
		return
	}

	delete(cm.sessions, id)
	session.Close()
}
func (cm *ConnectionManager) Get(id string) (*Session, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	session, ok := cm.sessions[id]
	return session, ok
}

// DisconnectUser removes and closes the user's current TCP session, if present.
func (cm *ConnectionManager) DisconnectUser(userID string) {
	cm.mu.Lock()
	session, ok := cm.sessions[userID]
	if ok {
		delete(cm.sessions, userID)
	}
	cm.mu.Unlock()
	if ok {
		_ = session.Close()
	}
}

// DisconnectSession closes the connection only when this exact login session
// currently owns the account. Other devices' active sessions are untouched.
func (cm *ConnectionManager) DisconnectSession(userID, sessionID string) bool {
	cm.mu.Lock()
	session, ok := cm.sessions[userID]
	if !ok || session.SessionID != sessionID || sessionID == "" {
		cm.mu.Unlock()
		return false
	}
	delete(cm.sessions, userID)
	cm.mu.Unlock()
	_ = session.Close()
	return true
}

// Register serializes the Redis claim and local socket replacement for a
// user without holding the connection map mutex during network I/O.
func (cm *ConnectionManager) Register(ctx context.Context, s *Session) error {
	lock := &cm.claimLocks[crc32.ChecksumIEEE([]byte(s.UserID))%uint32(len(cm.claimLocks))]
	lock.Lock()
	defer lock.Unlock()
	if cm.Claim != nil {
		room, match, err := cm.Claim(ctx, s.UserID, s.ConnectionID)
		if err != nil {
			return err
		}
		s.ResumeRoom, s.ResumeInstance = room, match
	}
	s.AuthStatus = true
	cm.Replace(s)
	return nil
}
