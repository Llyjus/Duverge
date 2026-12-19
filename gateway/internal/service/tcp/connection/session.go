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

type queuedUpdate struct {
	frames [][]byte
	size   int
}

type Session struct {
	ResumeRoom, ResumeInstance string
	gameMu                     sync.Mutex
	gameInstance               string
	gameRevision               uint64
	settledInstances           map[string]bool
	explorationRevision        uint64
	survivalRevision           uint64
	productionRevision         uint64
	contactsRevision           uint64
	tradeRevision              uint64
	tradeResultRevision        uint64
	spectatorRevision          uint64
	claimRevision              uint64
	mapRevision                uint64
	viewRevisions              map[string]uint64 // nil until the client opts in on join
	gameQueue                  []queuedUpdate
	gameQueueBytes             int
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

// QueueJoin binds subscription and response under one lock, before any push.
func (s *Session) QueueJoin(body []byte, instance string, private bool) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	s.gameInstance = instance
	s.gameRevision = 0
	s.mapRevision = 0
	s.explorationRevision = 0
	s.survivalRevision = 0
	s.productionRevision = 0
	s.contactsRevision = 0
	s.tradeRevision = 0
	s.tradeResultRevision = 0
	s.spectatorRevision = 0
	s.claimRevision = 0
	s.viewRevisions = nil
	if private {
		s.viewRevisions = make(map[string]uint64)
	}
	s.enqueueGame(body)
}

// QueueSettlement remembers completed games across joins on the same socket.
func (s *Session) QueueSettlement(instance string, body []byte) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if instance == "" || instance != s.gameInstance || s.settledInstances[instance] {
		return
	}
	if s.settledInstances == nil {
		s.settledInstances = make(map[string]bool)
	}
	s.settledInstances[instance] = true
	s.enqueueGame(body)
}

// QueueGame serializes the public timeline and correlated replies.
func (s *Session) QueueGame(body []byte, instance string, revision uint64) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if revision != 0 {
		if instance != s.gameInstance || revision <= s.gameRevision {
			return
		}
		s.gameRevision = revision
	}
	s.enqueueGame(body)
}

// WantsViews avoids encoding private frames for legacy clients. QueueView
// checks the subscription again under the session lock before enqueueing.
func (s *Session) WantsViews(instance string) bool {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	return s.viewRevisions != nil && s.gameInstance == instance
}

// Each target has its own revision. An empty view is an authoritative revocation.
func (s *Session) QueueView(instance, target string, revision uint64, frames [][]byte) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if instance == "" || instance != s.gameInstance || s.viewRevisions == nil ||
		target == "" || revision <= s.viewRevisions[target] || len(frames) == 0 {
		return
	}
	s.viewRevisions[target] = revision
	s.enqueueGame(frames...)
}

// Map deltas are only meaningful with the matching snapshot. A new
// join resets this timeline independently of player and movement versions.
func (s *Session) QueueMap(instance string, base, revision uint64, frames [][]byte) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if instance == "" || instance != s.gameInstance || s.viewRevisions == nil || revision <= s.mapRevision || len(frames) == 0 {
		return
	}
	if base != 0 && base != s.mapRevision {
		return
	}
	s.mapRevision = revision
	s.enqueueGame(frames...)
}

// Personal streams advance independently, even at the same revision.
func (s *Session) QueueExploration(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.explorationRevision)
}

func (s *Session) QueueClaim(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.claimRevision)
}

func (s *Session) QueueSurvival(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.survivalRevision)
}

func (s *Session) QueueProduction(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.productionRevision)
}

func (s *Session) QueueContacts(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.contactsRevision)
}

func (s *Session) QueueTrade(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.tradeRevision)
}

func (s *Session) QueueTradeResult(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.tradeResultRevision)
}

func (s *Session) QueueSpectator(instance string, revision uint64, frames [][]byte) {
	s.queuePersonal(instance, revision, frames, &s.spectatorRevision)
}

func (s *Session) queuePersonal(instance string, revision uint64, frames [][]byte, latest *uint64) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if instance == "" || instance != s.gameInstance || s.viewRevisions == nil || revision <= *latest || len(frames) == 0 {
		return
	}
	*latest = revision
	s.enqueueGame(frames...)
}

// Limit queued bytes as well as messages. One large view may span several
// frames. Admit all of them together so another push cannot interleave.
func (s *Session) enqueueGame(frames ...[]byte) {
	const maxQueuedBytes = 8 << 20
	size := 0
	for _, body := range frames {
		if len(body) == 0 || len(body) > MaxMessageSize {
			_ = s.Close()
			return
		}
		size += len(body)
	}
	if len(s.gameQueue) >= 32 || s.gameQueueBytes+size > maxQueuedBytes {
		_ = s.Close()
		return
	}
	idle := len(s.gameQueue) == 0
	s.gameQueue = append(s.gameQueue, queuedUpdate{frames, size})
	s.gameQueueBytes += size
	if idle {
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
		update := s.gameQueue[0]
		s.gameMu.Unlock()
		var err error
		for _, body := range update.frames {
			if err = s.WriteMessage(body); err != nil {
				break
			}
		}
		s.gameMu.Lock()
		s.gameQueueBytes -= update.size
		s.gameQueue[0] = queuedUpdate{}
		s.gameQueue = s.gameQueue[1:]
		if err != nil {
			s.gameQueue = nil
			s.gameQueueBytes = 0
			return
		}
	}
}

// QueueContactChat checks membership and enqueues under the same lock as QueueJoin.
func (s *Session) QueueContactChat(body []byte, instance string) {
	s.gameMu.Lock()
	defer s.gameMu.Unlock()
	if instance != "" && s.gameInstance == instance && !s.settledInstances[instance] {
		s.enqueueGame(body)
	}
}
