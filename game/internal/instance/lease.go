package instance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	serverPrefix      = "game_server:"
	heartbeatInterval = 5 * time.Second
	leaseTTL          = 15 * time.Second
)

// The local deadline uses monotonic time sampled BEFORE the Redis request.
// A paused process cannot resume play on an expired lease.
type serverLease struct {
	id     string
	until  atomic.Pointer[time.Time]
	cancel context.CancelFunc
	done   chan struct{}
	lost   chan struct{}
}

func (l *serverLease) valid() bool {
	if l == nil {
		return true
	}
	deadline := l.until.Load()
	return deadline != nil && time.Now().Before(*deadline)
}

var extendLease = redis.NewScript(`
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('PEXPIRE',KEYS[1],ARGV[2])`)

func (l *serverLease) renew(ctx context.Context, db *redis.Client) bool {
	next := time.Now().Add(leaseTTL)
	if !l.valid() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ok, err := extendLease.Run(ctx, db, []string{serverPrefix + l.id}, l.id, leaseTTL.Milliseconds()).Int()
	if err != nil {
		slog.Warn("game heartbeat failed", "error", err)
		return l.valid()
	}
	if ok != 1 || !l.valid() {
		l.until.Store(nil)
		return false
	}
	l.until.Store(&next)
	return true
}

func (l *serverLease) run(ctx context.Context, db *redis.Client) {
	defer close(l.done)
	defer l.until.Store(nil)
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !l.renew(ctx, db) {
				close(l.lost)
				return
			}
		}
	}
}

// RecoverMemory must be called before serving. Heartbeats continue throughout
// drain and stop with StopAll. Never recreate an expired process identity.
func (m *Manager) RecoverMemory(ctx context.Context, db *redis.Client) error {
	var token [16]byte
	rand.Read(token[:])
	l := &serverLease{id: hex.EncodeToString(token[:]), done: make(chan struct{}), lost: make(chan struct{})}
	until := time.Now().Add(leaseTTL)
	ok, err := db.SetNX(ctx, serverPrefix+l.id, l.id, leaseTTL).Result()
	if err != nil {
		return err
	}
	if !ok || !time.Now().Before(until) {
		return errors.New("could not acquire game process lease")
	}
	l.until.Store(&until)
	life, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	m.lease = l
	go l.run(life, db)
	return m.Recover(ctx, db)
}

func (m *Manager) LeaseLost() <-chan struct{} {
	if m.lease == nil {
		return nil
	}
	return m.lease.lost
}
