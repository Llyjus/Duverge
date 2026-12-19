package instance

import (
	"context"
	"errors"
	"fmt"
	"game/internal/config"
	"game/internal/team"
	"github.com/redis/go-redis/v9"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInstanceExists   = errors.New("instance already exists")
	ErrInstanceNotFound = errors.New("instance not found")
	ErrManagerClosed    = errors.New("instance manager is closed")
)

type Manager struct {
	rules     config.Rules
	lease     *serverLease
	handler   TaskHandler
	db        *redis.Client
	duration  time.Duration
	finish    func(context.Context, string) error
	loops     sync.WaitGroup
	mu        sync.RWMutex
	instances map[string]*GameInstance
	closed    bool
}

type Snapshot struct {
	ID        string
	State     State
	CreatedAt time.Time
	UpdatedAt time.Time
}

func NewManager() *Manager {
	return &Manager{rules: config.Defaults(), instances: make(map[string]*GameInstance)}
}

// CreateInstance starts and registers an instance. Startup is completed before
// registration; the manager lock is held only for the final uniqueness check.
func (m *Manager) CreateInstance(id string) (*GameInstance, error) {
	return m.CreateInstanceForRoom(id, "")
}

func (m *Manager) CreateInstanceForRoom(id, roomID string) (*GameInstance, error) {
	return m.CreateMatch(id, roomID, "", nil)
}
func (m *Manager) CreateMatch(id, roomID, mode string, users []string) (*GameInstance, error) {
	return m.CreateRoomMatch(id, roomID, "", mode, users)
}

func (m *Manager) CreateRoomMatch(id, roomID, kind, mode string, users []string) (*GameInstance, error) {
	switch kind {
	case "", "custom", "match", "league", "ranked":
	default:
		return nil, fmt.Errorf("unknown room type %q", kind)
	}
	lineup, e := team.New(mode, users)
	if e != nil {
		return nil, e
	}
	id = strings.TrimSpace(id)
	instance, err := NewGameInstanceForRoom(id, roomID)
	if err != nil {
		return nil, err
	}
	if err := instance.Start(); err != nil {
		_ = instance.Stop()
		return nil, fmt.Errorf("start instance %q: %w", id, err)
	}

	m.mu.Lock()
	if m.closed || !m.lease.valid() {
		m.mu.Unlock()
		_ = instance.Stop()
		return nil, ErrManagerClosed
	}
	if _, exists := m.instances[id]; exists {
		m.mu.Unlock()
		_ = instance.Stop()
		return nil, fmt.Errorf("%w: %s", ErrInstanceExists, id)
	}
	instance.private.RoomType = kind
	instance.private.Rules = m.rules
	instance.initSchedule(m.handler)
	if err := instance.seedLineup(lineup); err != nil {
		m.mu.Unlock()
		instance.cancel()
		return nil, err
	}
	if m.finish != nil && instance.roomID != "" {
		if m.duration > 0 && lineup.Mode == "" {
			instance.deadline = time.Now().Add(m.duration)
		}
		instance.db = m.db
		instance.lease = m.lease
		if err := instance.persistLocked(); err != nil {
			m.mu.Unlock()
			instance.cancel()
			return nil, err
		}
		m.instances[id] = instance
		m.loops.Add(1)
		go m.runMatch(instance, false)
	} else {
		m.instances[id] = instance
	}
	m.mu.Unlock()
	return instance, nil
}

// CompleteInstance records the game's explicit completion decision, delivers
// it to Room, and only then marks and removes the instance. A failed delivery
// leaves the instance in Finishing so callers can retry with the same event ID.
func (m *Manager) CompleteInstance(ctx context.Context, id string, notifier CompletionNotifier) (Completion, bool, error) {
	instance, err := m.GetInstance(id)
	if err != nil {
		return Completion{}, false, err
	}
	completion, _, err := instance.Complete()
	if err != nil {
		return Completion{}, false, err
	}
	instance.completionMu.Lock()
	defer instance.completionMu.Unlock()
	if instance.GetState() == StateFinished {
		return completion, true, nil
	}
	if notifier == nil {
		return completion, false, errors.New("game completion notifier is not configured")
	}
	accepted, err := notifier.NotifyGameCompleted(ctx, completion)
	if err != nil {
		return completion, false, fmt.Errorf("notify Room of completion %q: %w", completion.CompletionID, err)
	}
	if err := instance.markFinished(); err != nil {
		return completion, false, fmt.Errorf("mark instance %q finished: %w", id, err)
	}
	if err := m.RemoveInstance(id); err != nil {
		return completion, false, fmt.Errorf("remove completed instance %q: %w", id, err)
	}
	return completion, accepted, nil
}

func (m *Manager) GetInstance(id string) (*GameInstance, error) {
	id = strings.TrimSpace(id)
	m.mu.RLock()
	instance, exists := m.instances[id]
	m.mu.RUnlock()
	if !exists {
		return nil, fmt.Errorf("%w: %s", ErrInstanceNotFound, id)
	}
	return instance, nil
}

func (m *Manager) RemoveInstance(id string) error {
	id = strings.TrimSpace(id)
	m.mu.RLock()
	instance, exists := m.instances[id]
	m.mu.RUnlock()
	if !exists {
		return fmt.Errorf("%w: %s", ErrInstanceNotFound, id)
	}

	instance.mu.Lock()
	if instance.state == StateRunning {
		if err := instance.replaceLocked("", "delete"); err != nil {
			instance.mu.Unlock()
			return err
		}
		instance.state = StateStopped
		instance.cancel()
	}
	instance.mu.Unlock()
	if err := instance.Stop(); err != nil {
		return fmt.Errorf("stop instance %q: %w", id, err)
	}

	m.mu.Lock()
	if current, exists := m.instances[id]; exists && current == instance {
		delete(m.instances, id)
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) ListInstances() []Snapshot {
	m.mu.RLock()
	instances := make([]*GameInstance, 0, len(m.instances))
	for _, instance := range m.instances {
		instances = append(instances, instance)
	}
	m.mu.RUnlock()

	snapshots := make([]Snapshot, 0, len(instances))
	for _, instance := range instances {
		snapshots = append(snapshots, instance.snapshot())
	}
	sort.Slice(snapshots, func(i, j int) bool { return snapshots[i].ID < snapshots[j].ID })
	return snapshots
}

func (i *GameInstance) snapshot() Snapshot {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return Snapshot{ID: i.id, State: i.state, CreatedAt: i.createdAt, UpdatedAt: i.updatedAt}
}

func (m *Manager) GetInstanceCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.instances)
}

// StopAll permanently closes the manager and stops a snapshot of all current
// instances without holding the manager lock during lifecycle operations.
// The context bounds the wait for loop exit after cancellation.
func (m *Manager) StopAll(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	instances := make([]*GameInstance, 0, len(m.instances))
	for _, instance := range m.instances {
		instances = append(instances, instance)
	}
	m.mu.Unlock()

	if m.lease != nil {
		m.lease.cancel()
		<-m.lease.done
	}
	var stopErrors []error
	for _, instance := range instances {
		if err := instance.Stop(); err != nil {
			// A pending completion cannot be discarded as a normal STOP. Cancel
			// its delivery on server shutdown and surface the outstanding error.
			instance.cancel()
			stopErrors = append(stopErrors, fmt.Errorf("stop instance %q: %w", instance.GetID(), err))
		}
	}
	done := make(chan struct{})
	go func() { m.loops.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		stopErrors = append(stopErrors, err)
	}
	return errors.Join(stopErrors...)
}

// Drain closes admission while existing sessions and completion ACKs continue.
func (m *Manager) Drain(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for m.GetInstanceCount() > 0 {
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return ctx.Err()
		case <-m.LeaseLost():
			return errSuperseded
		}
	}
	return nil
}

// Configure sets defaults for matches created or migrated after startup.
func (m *Manager) Configure(r config.Rules) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.InitialFood >= 0 && r.Amount >= 0 && r.Interval >= time.Millisecond {
		m.rules = r
	}
}
