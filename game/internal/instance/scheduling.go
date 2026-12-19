package instance

import (
	"bytes"
	"context"
	"maps"
	"strings"
	"time"

	"game/internal/scheduler"
)

// TaskResult stores the most recent output and cumulative count for a task ID.
type TaskResult struct {
	Count   uint64
	LastDue time.Time
	Data    []byte
}

// TaskHandler runs under the instance lock and may be replayed after a failed
// write. It must be pure, bounded and must not call back into the instance.
type TaskHandler func(task scheduler.Task, previous TaskResult) ([]byte, error)

func NewTimedManagerWithHandler(duration time.Duration, finish func(context.Context, string) error, handler TaskHandler) *Manager {
	m := NewTimedManager(duration, finish)
	m.handler = handler
	return m
}

func (i *GameInstance) initSchedule(handler TaskHandler) {
	i.tasks = scheduler.New()
	i.results = make(map[string]TaskResult)
	i.handler = handler
	i.wake = make(chan struct{}, 1)
}

func (i *GameInstance) editTasks(edit func(*scheduler.Scheduler, time.Time) error) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := time.Now()
	if i.tasks == nil || !i.acceptsInput() {
		return ErrInvalidState
	}
	var before scheduler.Snapshot
	if i.db != nil && i.lease == nil {
		before = i.tasks.Snapshot()
	}
	if err := edit(i.tasks, now); err != nil {
		return err
	}
	if err := i.persistLocked(); err != nil {
		i.tasks, _ = scheduler.Restore(before)
		return err
	}
	select {
	case i.wake <- struct{}{}:
	default:
	}
	return nil
}
func (i *GameInstance) RegisterTask(t scheduler.Task) error {
	return i.editTasks(func(s *scheduler.Scheduler, now time.Time) error {
		if reserved(t.ID) {
			return scheduler.ErrInvalid
		}
		if _, used := i.results[t.ID]; used {
			return scheduler.ErrDuplicate
		}
		return s.Register(t, now)
	})
}
func (i *GameInstance) CancelTask(id string) error {
	return i.editTasks(func(s *scheduler.Scheduler, _ time.Time) error {
		if reserved(id) {
			return scheduler.ErrInvalid
		}
		return s.Cancel(id)
	})
}
func (i *GameInstance) CancelByOwner(kind scheduler.OwnerType, id string) (int, error) {
	var n int
	err := i.editTasks(func(s *scheduler.Scheduler, _ time.Time) error {
		for _, t := range s.GetTasksByOwner(kind, id) {
			if !reserved(t.ID) {
				s.Cancel(t.ID)
				n++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
func (i *GameInstance) UpdateInterval(id string, d time.Duration) error {
	return i.editTasks(func(s *scheduler.Scheduler, now time.Time) error {
		if reserved(id) {
			return scheduler.ErrInvalid
		}
		return s.UpdateInterval(id, d, now)
	})
}
func (i *GameInstance) Pause(id string) error {
	return i.editTasks(func(s *scheduler.Scheduler, now time.Time) error {
		if reserved(id) {
			return scheduler.ErrInvalid
		}
		return s.Pause(id, now)
	})
}
func (i *GameInstance) Resume(id string) error {
	return i.editTasks(func(s *scheduler.Scheduler, now time.Time) error {
		if reserved(id) {
			return scheduler.ErrInvalid
		}
		return s.Resume(id, now)
	})
}
func (i *GameInstance) Reschedule(id string, due time.Time) error {
	return i.editTasks(func(s *scheduler.Scheduler, now time.Time) error {
		if reserved(id) {
			return scheduler.ErrInvalid
		}
		return s.Reschedule(id, due, now)
	})
}
func (i *GameInstance) GetProgress(id string) (float64, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if i.tasks == nil {
		return 0, ErrInvalidState
	}
	return i.tasks.GetProgress(id, time.Now())
}
func (i *GameInstance) GetTasksByOwner(kind scheduler.OwnerType, id string) []scheduler.Task {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if i.tasks == nil {
		return nil
	}
	return i.tasks.GetTasksByOwner(kind, id)
}
func (i *GameInstance) GetTask(id string) (scheduler.Task, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if i.tasks == nil {
		return scheduler.Task{}, false
	}
	return i.tasks.Get(id)
}
func (i *GameInstance) TaskResult(id string) (TaskResult, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	r, ok := i.results[id]
	r.Data = bytes.Clone(r.Data)
	return r, ok
}

const batchLimit = 64

// A zero wake time with complete=false waits for the next command.
// A decisive siege, legacy deadline or restored completion triggers delivery.
func (i *GameInstance) step(replayPending bool) (wake time.Time, complete bool, err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.stepLocked(replayPending, time.Now())
}
func (i *GameInstance) stepLocked(replayPending bool, now time.Time) (time.Time, bool, error) {
	// Before the deadline the explicit caller owns completion retries. Neither
	// the startup timer nor an old task wake should race that caller. A restored
	// outbox has no caller, so it must be delivered immediately.
	if i.state == StateFinishing && i.completion.Settlement == "" && !replayPending && (i.deadline.IsZero() || now.Before(i.deadline)) {
		return i.deadline, false, nil
	}
	if i.state != StateRunning || (!i.deadline.IsZero() && !now.Before(i.deadline)) {
		return time.Time{}, true, nil
	}
	if !i.lease.valid() {
		return time.Time{}, false, errSuperseded
	}
	next, ok := i.tasks.NextDeadline()
	if !ok || (!i.deadline.IsZero() && !next.Before(i.deadline)) {
		return i.deadline, false, nil
	}
	if now.Before(next) {
		return next, false, nil
	}
	before := i.tasks.Snapshot()
	undo := mineUndo{}
	original := i.private.clone()
	water := i.board.WaterWorkers
	rosters := maps.Clone(i.gameplay)
	known := maps.Clone(i.knowledge)
	changed := false
	previous := make(map[string]TaskResult)
	rollback := func() {
		undo.restore(i)
		i.restoreOccupants(original.Events.Sites)
		i.gameplay = rosters
		i.board.WaterWorkers = water
		i.knowledge = known
		i.private = original
		i.tasks, _ = scheduler.Restore(before)
		for id, r := range previous {
			if r.Count == 0 {
				delete(i.results, id)
			} else {
				i.results[id] = r
			}
		}
	}
	// Consume one deadline at a time: scouting the final frontier cell
	// can pause a recurring task before its next overdue cycle.
	for range batchLimit {
		due := i.tasks.PopDue(now, 1)
		if len(due) == 0 {
			break
		}
		task := due[0]
		if task.ID == marketTask {
			if err := i.advanceMarket(task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if strings.HasPrefix(task.ID, shieldPrefix) {
			if err := i.baseChanged(task.OwnerID); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if task.ID == protectionTask {
			if err := i.expireProtection(task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if id, ok := strings.CutPrefix(task.ID, battlePrefix); ok {
			if err := i.resolveBattle(id, task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			if i.winnerTeam() != 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(task.ID, consumptionPrefix) {
			if err := i.consume(task.OwnerID, task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if strings.HasPrefix(task.ID, productionPrefix) {
			if err := i.collect(task.OwnerID, task.Due, undo); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if task.ID == resourceTask {
			if err := i.spawnResource(task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if strings.HasPrefix(task.ID, explorationPrefix) {
			if err := i.finishContest(task.OwnerID, task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if strings.HasPrefix(task.ID, waterPrefix) {
			if err := i.expireWater(task.OwnerID, task.Due); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if strings.HasPrefix(task.ID, incomePrefix) {
			w := i.private.Wallets[task.OwnerID]
			if err := w.Recruitment.Credit(1); err != nil {
				rollback()
				return i.deadline, false, err
			}
			i.private.Wallets[task.OwnerID] = w
			if err := i.settle(task.OwnerID, now); err != nil {
				rollback()
				return i.deadline, false, err
			}
			changed = true
			continue
		}
		if key, ok := strings.CutPrefix(task.ID, expiryPrefix); ok {
			delete(i.private.Grants, key)
			changed = true
			continue
		}
		r := i.results[task.ID]
		if _, seen := previous[task.ID]; !seen {
			previous[task.ID] = r
		}
		if i.handler != nil {
			r.Data = bytes.Clone(r.Data)
			data, err := i.handler(task, r)
			if err != nil {
				rollback()
				return i.deadline, false, err
			}
			r.Data = bytes.Clone(data)
		}
		r.Count++
		r.LastDue = task.Due
		i.results[task.ID] = r
	}
	persist := i.persistLocked
	if changed {
		persist = i.commitPrivate
	}
	if err := persist(); err != nil {
		rollback()
		return i.deadline, false, err
	}
	return now, i.state == StateFinishing, nil
}
