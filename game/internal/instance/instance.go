package instance

import (
	"context"
	"errors"
	"game/internal/config"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/technology"
	"game/internal/tile"
	"game/internal/world"
	"github.com/redis/go-redis/v9"
	"strings"
	"sync"
	"time"

	gamev1 "game/proto/gateway/gen"
)

var (
	ErrInvalidInstanceID = errors.New("instance ID must not be empty")
	ErrInvalidState      = errors.New("operation is not valid for the current instance state")
)

// State aliases the shared wire enum so the lifecycle state has one definition.
type State = gamev1.InstanceState

const (
	StateUnspecified = gamev1.InstanceState_INSTANCE_STATE_UNSPECIFIED
	StateStarting    = gamev1.InstanceState_INSTANCE_STATE_STARTING
	StateRunning     = gamev1.InstanceState_INSTANCE_STATE_RUNNING
	StateDraining    = gamev1.InstanceState_INSTANCE_STATE_DRAINING
	StateStopped     = gamev1.InstanceState_INSTANCE_STATE_STOPPED
	StateFailed      = gamev1.InstanceState_INSTANCE_STATE_FAILED
	StateFinishing   = gamev1.InstanceState_INSTANCE_STATE_FINISHING
	StateFinished    = gamev1.InstanceState_INSTANCE_STATE_FINISHED
)

var (
	ErrCompletionPending       = errors.New("game completion notification is pending")
	ErrInvalidCompletionTarget = errors.New("game instance has no room association")
)

type Completion struct {
	Settlement   string `json:",omitempty"`
	CompletionID string
	InstanceID   string
	RoomID       string
	CompletedAt  time.Time
}

type CompletionNotifier interface {
	NotifyGameCompleted(context.Context, Completion) (bool, error)
}

type GameInstance struct {
	techRules    technology.Providers
	board        *world.Map
	knowledge    map[string]personalMap
	mineChanges  map[int]tile.Deposit
	worldRecord  *worldRecord
	private      privateState
	dispatch     *dispatch
	tasks        *scheduler.Scheduler
	handler      TaskHandler
	results      map[string]TaskResult
	wake         chan struct{}
	db           *redis.Client
	lease        *serverLease
	pendingSaved bool
	saved        string
	deadline     time.Time // Immutable after registration. Retains the monotonic clock.
	players      map[string]Player
	gameplay     map[string]player.State
	revision     uint64
	mu           sync.RWMutex
	completionMu sync.Mutex
	id           string
	roomID       string
	state        State
	createdAt    time.Time
	updatedAt    time.Time
	ctx          context.Context
	cancel       context.CancelFunc
	completion   Completion
}

func NewGameInstance(id string) (*GameInstance, error) {
	return NewGameInstanceForRoom(id, "")
}

func NewGameInstanceForRoom(id, roomID string) (*GameInstance, error) {
	return newWithWorld(id, roomID, nil, nil)
}
func newWithWorld(id, roomID string, saved *worldRecord, players map[string]Player) (*GameInstance, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrInvalidInstanceID
	}

	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())
	i := &GameInstance{
		players:   players,
		private:   newPrivate(config.Defaults()),
		id:        id,
		gameplay:  make(map[string]player.State),
		roomID:    strings.TrimSpace(roomID),
		state:     StateStarting,
		createdAt: now,
		updatedAt: now,
		ctx:       ctx,
		cancel:    cancel,
	}
	if err := i.initWorld(saved); err != nil {
		cancel()
		return nil, err
	}
	i.initSchedule(nil)
	return i, nil
}

// Start transitions a newly created instance to Running. A running instance
// is already started; stopped instances cannot be restarted.
func (i *GameInstance) Start() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	switch i.state {
	case StateStarting:
		i.state = StateRunning
		i.updatedAt = time.Now().UTC()
		return nil
	case StateRunning:
		return nil
	default:
		return ErrInvalidState
	}
}

// Stop is idempotent. It cancels the instance context and marks the instance
// stopped. The match loop observes cancellation.
func (i *GameInstance) Stop() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.state == StateStopped || i.state == StateFinished {
		return nil
	}
	if i.state == StateFinishing {
		return ErrCompletionPending
	}
	i.state = StateDraining
	i.updatedAt = time.Now().UTC()
	i.cancel()
	i.state = StateStopped
	i.updatedAt = time.Now().UTC()
	return nil
}

// Complete records an explicit completion decision from game logic. This
// method never evaluates game rules itself.
func (i *GameInstance) Complete() (Completion, bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state == StateFinishing {
		return i.completion, false, i.persistLocked()
	}
	if i.state == StateFinished {
		return i.completion, false, nil
	}
	if i.state != StateRunning || i.private.Lineup.Mode != "" {
		return Completion{}, false, ErrInvalidState
	}
	if i.roomID == "" {
		return Completion{}, false, ErrInvalidCompletionTarget
	}
	now := time.Now().UTC()
	i.completion = Completion{
		CompletionID: "game-completion:" + i.id,
		InstanceID:   i.id,
		RoomID:       i.roomID,
		CompletedAt:  now,
	}
	i.state = StateFinishing
	i.updatedAt = now
	return i.completion, true, i.persistLocked()
}

func (i *GameInstance) markFinished() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state == StateFinished {
		return nil
	}
	if i.state != StateFinishing {
		return ErrInvalidState
	}
	if err := i.replaceLocked("", "delete"); err != nil {
		return err
	}
	i.state = StateFinished
	i.updatedAt = time.Now().UTC()
	i.cancel()
	return nil
}

func (i *GameInstance) GetID() string {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.id
}

func (i *GameInstance) GetState() State {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.state
}

func (i *GameInstance) GetCreatedAt() time.Time {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.createdAt
}

func (i *GameInstance) GetUpdatedAt() time.Time {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.updatedAt
}

func (i *GameInstance) Context() context.Context { return i.ctx }

// RoomID is immutable for the lifetime of an instance.
func (i *GameInstance) RoomID() string { return i.roomID }
