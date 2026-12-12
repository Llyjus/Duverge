package instance

import (
	"context"
	"errors"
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
)

type GameInstance struct {
	mu        sync.RWMutex
	id        string
	state     State
	createdAt time.Time
	updatedAt time.Time
	ctx       context.Context
	cancel    context.CancelFunc
}

func NewGameInstance(id string) (*GameInstance, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrInvalidInstanceID
	}

	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.Background())
	return &GameInstance{
		id:        id,
		state:     StateStarting,
		createdAt: now,
		updatedAt: now,
		ctx:       ctx,
		cancel:    cancel,
	}, nil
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
// stopped; there is no game loop to wait for at this stage.
func (i *GameInstance) Stop() error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.state == StateStopped {
		return nil
	}
	if i.state == StateFailed {
		i.cancel()
		return nil
	}
	i.state = StateDraining
	i.updatedAt = time.Now().UTC()
	i.cancel()
	i.state = StateStopped
	i.updatedAt = time.Now().UTC()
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
