package connection

import (
	"net"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Timeouts struct {
	Unauthenticated time.Duration
	Idle            time.Duration
	Operation       time.Duration
	Write           time.Duration
}

type Session struct {
	ResumeRoom, ResumeInstance string
	gameMu                     sync.Mutex
	gameInstance               string
	gameRevision               uint64
	gameQueue                  [][]byte
	Conn                       net.Conn
	UserID                     string
	SessionID                  string
	JWTID                      string
	DeviceID                   string
	GatewayID                  string
	ConnectionID               string
	ConnectedAt                time.Time
	OwnershipVersion           uint64
	AuthStatus                 bool

	// Add a mutex to prevent concurrent writes to the connection
	// and ensure thread safety.
	writeMutex     sync.Mutex
	closeOnce      sync.Once
	disconnectOnce sync.Once
	// Add a write timeout to the session
	// to prevent indefinite blocking on writes.
	writeTimeout time.Duration
}

func NewSession(conn net.Conn, writeTimeout time.Duration) *Session {
	return &Session{
		Conn:         conn,
		writeTimeout: writeTimeout,
		ConnectionID: uuid.NewString(),
		ConnectedAt:  time.Now().UTC(),
		GatewayID:    os.Getenv("GATEWAY_ID"),
	}
}

func (s *Session) WriteMessage(body []byte) error {
	s.writeMutex.Lock()
	defer s.writeMutex.Unlock()

	if err := s.Conn.SetWriteDeadline(time.Now().Add(s.writeTimeout)); err != nil {
		_ = s.Close()
		return err
	}
	err := WriteMessage(s.Conn, body)
	if err != nil {
		_ = s.Close()
	}
	return err
}

func (s *Session) Close() error {
	var err error

	s.closeOnce.Do(func() {
		err = s.Conn.Close()
	})

	return err
}

// QueueGame serializes per-connection pushes without blocking the shared gRPC
// reader on a slow socket. A new login must explicitly join before receiving state.
func (s *Session) QueueGame(body []byte, instance string, join bool, revision uint64) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if join {
		s.gameInstance = instance
		s.gameRevision = 0
	}
	if revision != 0 {
		if instance != s.gameInstance || revision <= s.gameRevision {
			return
		}
		s.gameRevision = revision
	}
	if len(s.gameQueue) >= 32 || len(body) > MaxMessageSize {
		_ = s.Close()
		return
	}
	s.gameQueue = append(s.gameQueue, body)
	if len(s.gameQueue) == 1 {
		go s.drainGame()
	}
}
func (s *Session) Joined(id string) bool {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	return id != "" && id == s.gameInstance
}
func (s *Session) drainGame() {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	for len(s.gameQueue) > 0 {
		body := s.gameQueue[0]
		s.gameMu.Unlock()
		err := s.WriteMessage(body)
		s.gameMu.Lock()
		s.gameQueue[0] = nil
		s.gameQueue = s.gameQueue[1:]
		if err != nil {
			s.gameQueue = nil
			return
		}
	}
}
