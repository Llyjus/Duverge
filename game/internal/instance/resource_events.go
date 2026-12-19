package instance

import (
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/resourceevent"
	"game/internal/scheduler"
	"game/internal/tile"
	"maps"
	"math"
	"time"
)

const resourceTask = "game/resource"
const retryDelay = 10 * time.Second

// One global deadline. Pending rewards are indexed by absolute cell, never
// included in the world preview, tile history or public player snapshots.
type eventState struct {
	Index   uint64
	Due     time.Time
	Pending map[int]economy.ID
	Claims  map[string]uint64
	Sites   map[int]tile.Worker
	notices []claimNotice
}

func (s eventState) clone() eventState {
	s.Pending = maps.Clone(s.Pending)
	s.Claims = maps.Clone(s.Claims)
	s.Sites = maps.Clone(s.Sites)
	return s
}

func (i *GameInstance) scheduleResource(due time.Time) error {
	err := i.tasks.Register(scheduler.Task{ID: resourceTask, Type: "resource", OwnerType: scheduler.Global, Interval: due.Sub(i.createdAt)}, i.createdAt)
	if err == nil {
		i.private.Events.Due = due
	}
	return err
}
func (i *GameInstance) cell(p tile.Position) int { return p.Y*i.board.Config.Width + p.X }
func (i *GameInstance) position(n int) tile.Position {
	return tile.Position{X: n % i.board.Config.Width, Y: n / i.board.Config.Width}
}

func (i *GameInstance) spawnResource(at time.Time) error {
	s := &i.private.Events
	if !at.Equal(s.Due) {
		return ErrInvalidState
	}
	region, p, ok := resourceevent.Select(i.board, i.worldRecord.Seed, s.Index, s.Pending)
	if !ok {
		return i.scheduleResource(at.Add(retryDelay))
	}
	for user, known := range i.knowledge {
		if i.gameplay[user].Status() != player.Active {
			continue
		}
		next := known.Fog.Clone()
		changed, err := next.ResetRegion(i.board, region)
		if err != nil {
			return err
		}
		if !changed {
			continue
		}
		if known.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		i.knowledge[user] = personalMap{known.Revision + 1, next}
		if err := i.resetWorkers(user, known.Fog, next, region, at); err != nil {
			return err
		}
		if err := i.syncExploration(user, at); err != nil {
			return err
		}
	}
	if s.Pending == nil {
		s.Pending = map[int]economy.ID{}
	}
	s.Pending[i.cell(p)] = resourceevent.Schedule(s.Index).Resource
	s.Index++
	due := i.createdAt.Add(resourceevent.Schedule(s.Index).At)
	if !due.After(at) {
		due = at.Add(time.Nanosecond)
	}
	return i.scheduleResource(due)
}

// A completed exploration precedes the reset at the same timestamp. Advance
// all contestants in this transaction even at the scheduler batch boundary.
func (i *GameInstance) finishContest(user string, due time.Time) error {
	target := i.private.Exploration[user].Target
	if target == nil || i.private.Events.Pending[i.cell(*target)] == 0 {
		return i.finishExploration(user, due)
	}
	users := []string{user}
	for other, state := range i.private.Exploration {
		if other == user || state.Target == nil || *state.Target != *target {
			continue
		}
		id := explorationPrefix + other
		if task, ok := i.tasks.Get(id); ok && !task.Paused && task.Due.Equal(due) {
			if err := i.tasks.Advance(id, due); err != nil {
				return err
			}
			users = append(users, other)
		}
	}
	for _, u := range users {
		if err := i.finishExploration(u, due); err != nil {
			return err
		}
		if i.knowledge[u].Fog.Knowledge(*target) != fog.Scouted {
			return ErrInvalidState
		}
	}
	winner := resourceevent.Winner(i.worldRecord.Seed^int64(i.cell(*target)), i.private.Events.Index, users)
	return i.claim(winner, *target)
}

func (i *GameInstance) claim(user string, p tile.Position) error {
	s := &i.private.Events
	n := i.cell(p)
	id, ok := s.Pending[n]
	if !ok {
		return nil
	}
	if i.knowledge[user].Fog.Knowledge(p) != fog.Scouted || s.Claims[user] == math.MaxUint64 {
		return ErrInvalidState
	}
	w := i.private.Wallets[user]
	if err := w.Resources.Add(id, 1); err != nil {
		return err
	}
	i.private.Wallets[user] = w
	delete(s.Pending, n)
	if s.Claims == nil {
		s.Claims = map[string]uint64{}
	}
	s.Claims[user]++
	if score := i.score(user); score != nil {
		score.Claims++
	}
	if i.dispatch != nil {
		if session, ok := i.dispatch.ready[user]; ok {
			s.notices = append(s.notices, claimNotice{user, session, s.Claims[user], id})
		}
	}
	return nil
}

// An incoming action can beat the timer goroutine to the lock. Flush shared
// deadlines in heap order before allowing a single player's local catch-up.
func (i *GameInstance) flushResources(now time.Time) error {
	if i.private.Events.Due.IsZero() {
		if err := i.scheduleResource(i.createdAt.Add(resourceevent.Schedule(0).At)); err != nil {
			return err
		}
	}
	for {
		due := !i.private.Events.Due.After(now)
		if d := i.marketDue(); !d.IsZero() && !d.After(now) {
			due = true
		}
		for u := range i.players {
			if t, ok := i.tasks.Get(shieldPrefix + u); ok && !now.Before(t.Due) {
				due = true
				break
			}
		}
		if t, ok := i.tasks.Get(protectionTask); ok && !now.Before(t.Due) {
			due = true
		}
		for _, m := range i.private.Battles.Active {
			if !m.Due.After(now) {
				due = true
				break
			}
			for _, side := range m.Sides {
				if deadline := i.private.Life[side.User].Deadline; !deadline.IsZero() && !deadline.After(now) {
					due = true
					break
				}
			}
		}
		for user := range i.private.Consumption {
			if t, ok := i.tasks.Get(consumptionPrefix + user); ok && !t.Due.After(now) {
				due = true
				break
			}
		}
		for user := range i.private.Production {
			if t, ok := i.tasks.Get(productionPrefix + user); ok && !t.Due.After(now) {
				due = true
				break
			}
		}
		if !due && (len(i.private.Events.Pending) > 0 || len(i.private.Events.Sites) > 0) {
			for user := range i.private.Exploration {
				if t, ok := i.tasks.Get(explorationPrefix + user); ok && !t.Paused && !t.Due.After(now) {
					due = true
					break
				}
			}
		}
		if !due {
			return nil
		}
		if _, ok := i.tasks.Get(resourceTask); !ok {
			return ErrInvalidState
		}
		_, done, err := i.stepLocked(false, now)
		if err != nil {
			return err
		}
		if done {
			return ErrInvalidState
		}
	}
}

func (i *GameInstance) restoreEvents(expected map[string]bool) error {
	s := &i.private.Events
	task, ok := i.tasks.Get(resourceTask)
	expected[resourceTask] = true
	if s.Due.IsZero() {
		if ok || s.Index != 0 || len(s.Pending)+len(s.Claims)+len(s.Sites) != 0 {
			return ErrInvalidState
		}
		if len(i.players) == 0 {
			return nil
		}
		return i.scheduleResource(i.createdAt.Add(resourceevent.Schedule(0).At))
	}
	if !ok || task.Type != "resource" || task.OwnerType != scheduler.Global || task.OwnerID != "" || task.Recurring || task.Paused || !task.Due.Equal(s.Due) || task.Interval != s.Due.Sub(i.createdAt) || s.Index > uint64(math.MaxInt64/(5*time.Minute)) || s.Due.Before(i.createdAt.Add(resourceevent.Schedule(s.Index).At)) {
		return ErrInvalidState
	}
	total := uint64(len(s.Pending))
	for u, c := range s.Claims {
		if _, ok := i.players[u]; !ok || c == 0 || c > s.Index || total > s.Index-c {
			return ErrInvalidState
		}
		total += c
	}
	if total != s.Index {
		return ErrInvalidState
	}
	counts := map[economy.ID]uint64{}
	for n, id := range s.Pending {
		if n < 0 || n >= len(i.board.Tiles) || id < economy.Tier1Core || id > economy.ManaStone {
			return ErrInvalidState
		}
		t := i.board.Tiles[n]
		if t.Terrain == tile.Water || t.Building != "" || t.InfiniteCrop || t.Mine != (tile.Deposit{}) {
			return ErrInvalidState
		}
		counts[id]++

		for user, k := range i.knowledge {
			if i.gameplay[user].Status() == player.Active && k.Fog.Knowledge(i.position(n)) == fog.Scouted {
				return ErrInvalidState
			}
		}
	}
	for j, id := range []economy.ID{economy.Tier1Core, economy.Tier2Core, economy.Tier3Core, economy.ManaStone} {
		start := []uint64{0, 4, 6, 7}[j]
		if s.Index <= start && counts[id] > 0 || s.Index > start && counts[id] > min(s.Index-start, []uint64{4, 2, 1, math.MaxUint64}[j]) {
			return ErrInvalidState
		}
	}
	return i.restoreSites()
}
