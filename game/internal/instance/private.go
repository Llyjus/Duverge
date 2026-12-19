package instance

import (
	"game/internal/config"
	"game/internal/diplomacy"
	"game/internal/economy"
	"game/internal/exploration"
	"game/internal/player"
	"game/internal/recruitment"
	"game/internal/scheduler"
	"game/internal/survival"
	"game/internal/team"
	"game/internal/technology"
	"game/internal/tile"
	"game/internal/trade"
	"game/internal/visibility"
	"maps"
	"math"
	"strings"
	"time"
)

type Wallet struct {
	FoodDebt    int64
	Resources   economy.Inventory
	Recruitment recruitment.Account
}
type privateState struct {
	Draft           *draftState `json:",omitempty"`
	Market          trade.Market
	Contacts        diplomacy.Contacts          `json:",omitempty"`
	Technologies    map[string]technology.State `json:",omitempty"` // Copy on write. Missing entries start at Lv.0.
	Scores          [4]tally
	Watching        map[string]string
	Eliminations    []Elimination
	Lineup          team.Lineup
	RoomType        string `json:",omitempty"`
	Linked          [2]bool
	Controls        map[int]siteControl
	CollisionWindow time.Duration
	Battles         battleState
	Consumption     map[string]upkeep
	Production      map[string]productionState
	Events          eventState
	Life            map[string]life
	Exploration     map[string]exploration.State
	Rules           config.Rules
	Wallets         map[string]Wallet
	Grants          visibility.Grants
	Revision        uint64
}

func newPrivate(r config.Rules) privateState {
	return privateState{Consumption: map[string]upkeep{}, Production: map[string]productionState{}, Life: map[string]life{}, Exploration: make(map[string]exploration.State), Rules: r, Wallets: map[string]Wallet{}, Grants: visibility.Grants{}}
}
func (p privateState) clone() privateState {
	p.Market = p.Market.Clone()
	p.Watching = maps.Clone(p.Watching)
	p.Consumption = maps.Clone(p.Consumption)
	p.Production = maps.Clone(p.Production)
	p.Events = p.Events.clone()
	p.Controls = maps.Clone(p.Controls)
	p.Battles.Active = maps.Clone(p.Battles.Active)
	p.Life = maps.Clone(p.Life)
	p.Exploration = maps.Clone(p.Exploration) // States are copied before mutation.
	p.Wallets = maps.Clone(p.Wallets)
	p.Grants = maps.Clone(p.Grants)
	return p
}

const incomePrefix = "game/recruitment/"
const expiryPrefix = "game/visibility/"

func reserved(id string) bool {
	return id == marketTask || strings.HasPrefix(id, shieldPrefix) || id == protectionTask || strings.HasPrefix(id, battlePrefix) || strings.HasPrefix(id, consumptionPrefix) || strings.HasPrefix(id, productionPrefix) || id == resourceTask || strings.HasPrefix(id, waterPrefix) || strings.HasPrefix(id, explorationPrefix) || strings.HasPrefix(id, incomePrefix) || strings.HasPrefix(id, expiryPrefix)
}

func (i *GameInstance) initWallet(user string, now time.Time) error {
	r := i.private.Rules
	w := Wallet{Resources: economy.Inventory{r.InitialFood}, Recruitment: recruitment.NewStarting()}
	w.Recruitment.Amount = r.Amount
	if i.gameplay[user].Status() == player.Active {
		start := i.createdAt
		if start.IsZero() {
			start = now
		}
		cycles := max(0, int64(min(now.Sub(start), survival.GracePeriod)/r.Interval))

		if cycles > 0 {
			if err := w.Recruitment.Credit(cycles); err != nil {
				return err
			}
		}
		task := scheduler.Task{ID: incomePrefix + user, Type: "recruitment", OwnerType: scheduler.Player, OwnerID: user, Recurring: true, Interval: r.Interval}
		if err := i.tasks.Register(task, start.Add(time.Duration(cycles)*r.Interval)); err != nil {
			return err
		}
	}
	i.private.Wallets[user] = w
	return nil
}

func (i *GameInstance) Wallet(user string) (Wallet, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	w, ok := i.private.Wallets[user]
	return w, ok
}

// Settle exactly the cycles due at the command's clock sample, including
// the boundary. The scheduler and wallet are committed together.
func (i *GameInstance) settle(user string, now time.Time) error {
	// A delayed income tick must not skip the next debt decision.
	if c, ok := i.tasks.Get(consumptionPrefix + user); ok && !now.Before(c.Due) {
		now = c.Due.Add(-time.Nanosecond)
	}
	if d := i.private.Events.Due; !d.IsZero() && now.After(d) {
		now = d
	}
	if d := i.private.Life[user].Deadline; !d.IsZero() && now.After(d) {
		now = d
	}
	id := incomePrefix + user
	t, ok := i.tasks.Get(id)
	if !ok || t.Paused || now.Before(t.Due) {
		return nil
	}
	cycles := 1 + int64(now.Sub(t.Due)/t.Interval)
	w := i.private.Wallets[user]
	if err := w.Recruitment.Credit(cycles); err != nil {
		return err
	}
	if err := i.tasks.Advance(id, now); err != nil {
		return err
	}
	i.private.Wallets[user] = w
	return nil
}

// privateEdit holds the same lock as Move. Player values are copy-on-write.
func (i *GameInstance) privateEdit(user string, edit func(time.Time) error) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := time.Now()
	if !i.acceptsInput() || i.gameplay[user].Status() != player.Active {
		return ErrInvalidState
	}
	return i.transact(user, now, edit)
}

func (i *GameInstance) transact(user string, now time.Time, edit func(time.Time) error) error {
	wasActive := i.gameplay[user].Status() == player.Active
	if err := i.flushResources(now); err != nil {
		return err
	}
	if wasActive && i.gameplay[user].Status() != player.Active {
		return ErrInvalidState
	}
	old, queue := i.private.clone(), i.tasks.Snapshot()
	p, s := i.players[user], i.gameplay[user]
	water := i.board.WaterWorkers
	rosters := maps.Clone(i.gameplay)
	revision := i.revision
	known := maps.Clone(i.knowledge)
	err := i.settleLife(user, now)
	if err == nil {
		err = edit(now)
	}
	if err == nil && s.Attributes().Population.Exploration != i.explorers(user) {
		err = i.syncExploration(user, now)
	}
	if err == nil {
		err = i.commitPrivate()
	}
	if err != nil {
		i.restoreOccupants(old.Events.Sites)
		i.private = old
		i.tasks, _ = scheduler.Restore(queue)
		i.players[user], i.gameplay = p, rosters
		i.board.WaterWorkers = water
		i.knowledge = known
		i.revision = revision
	}
	return err
}
func (i *GameInstance) commitPrivate() error {
	if i.private.Revision == math.MaxUint64 {
		return ErrInvalidState
	}
	i.private.Revision++
	oldState, oldCompletion, updated := i.state, i.completion, i.updatedAt
	if winner := i.winnerTeam(); winner != 0 {
		if err := i.freeze(winner); err != nil {
			return err
		}
	}
	if err := i.persistLocked(); err != nil {
		i.state, i.completion, i.updatedAt = oldState, oldCompletion, updated
		return err
	}
	select {
	case i.wake <- struct{}{}:
	default:
	}
	if i.dispatch != nil {
		i.dispatch.claims = append(i.dispatch.claims, i.private.Events.notices...)
	}
	i.private.Events.notices = nil
	i.notifyLocked()
	return nil
}
func (i *GameInstance) ApplyResources(user string, changes ...economy.Change) error {
	return i.privateEdit(user, func(now time.Time) error {
		w := i.private.Wallets[user]
		for _, change := range changes {
			if change.Resource == economy.Food && change.Delta > 0 {
				if err := w.creditFood(change.Delta); err != nil {
					return err
				}
			} else if err := w.Resources.Apply(change); err != nil {
				return err
			}
		}
		i.private.Wallets[user] = w
		return i.syncFood(user, now)
	})
}
func (i *GameInstance) SetRecruitmentAmount(user string, amount int64) error {
	if amount < 0 {
		return recruitment.ErrInvalid
	}
	return i.privateEdit(user, func(time.Time) error {
		w := i.private.Wallets[user]
		w.Recruitment.Amount = amount
		i.private.Wallets[user] = w
		return nil
	})
}
func (i *GameInstance) SetRecruitmentInterval(user string, d time.Duration) error {
	if d < time.Millisecond {
		return scheduler.ErrInvalid
	}
	return i.privateEdit(user, func(now time.Time) error { return i.tasks.UpdateInterval(incomePrefix+user, d, now) })
}
func (i *GameInstance) PauseRecruitment(user string) error {
	return i.holdRecruitment(user, true)
}
func (i *GameInstance) ResumeRecruitment(user string) error {
	return i.holdRecruitment(user, false)
}
func (i *GameInstance) Recruit(gateway, user string, seq uint64, data []byte) (Update, error) {
	r, err := recruitment.Parse(data)
	if err != nil {
		return Update{}, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || i.gameplay[user].Status() != player.Active || gateway == "" || route.Gateway != gateway || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	err = i.transact(user, time.Now(), func(at time.Time) error {
		if err := i.accrueFood(user, at); err != nil {
			return err
		}
		i.revision++
		w := i.private.Wallets[user]
		s := i.gameplay[user]
		t, ok := s.Loadout().ByID(r.TemplateID)
		if r.TemplateID == "" {
			t, ok = s.Loadout().Lookup(r.Profession, r.Cost)
		}
		if !ok {
			return recruitment.ErrInvalid
		}
		if err := w.Recruitment.SpendFor(t.Profession, int64(t.Cost*r.Quantity)); err != nil {
			return err
		}
		if score := i.score(user); score != nil {
			score.Recruited += r.Quantity
		}
		if err := s.AddBatchByID(t.ID, r.Quantity); err != nil {
			return err
		}
		route.Sequence = seq
		i.players[user] = route
		i.private.Wallets[user] = w
		i.gameplay[user] = s
		return nil
	})

	if err != nil {
		return Update{}, err
	}
	return i.snapshotPlayers(), nil
}
func (i *GameInstance) Grant(g visibility.Grant) error {
	g.Fields &^= visibility.BaseHP
	if !g.Valid() {
		return ErrInvalidState
	}
	return i.privateEdit(g.Viewer, func(now time.Time) error {
		if i.gameplay[g.Target].Status() != player.Active {
			return ErrInvalidState
		}
		i.removeGrant(g.Key())
		if !g.Expires.IsZero() {
			// Scheduler storage and checkpoint timestamps use wall time. Strip both
			// monotonic readings before computing the persisted absolute deadline.
			now = now.UTC()
			g.Expires = g.Expires.UTC()
			if !g.Expires.After(now) || !now.Add(g.Expires.Sub(now)).Equal(g.Expires) {
				return scheduler.ErrInvalid
			}
			task := scheduler.Task{ID: expiryPrefix + g.Key(), Type: "visibility", OwnerType: scheduler.Player, OwnerID: g.Viewer, Interval: g.Expires.Sub(now)}
			if err := i.tasks.Register(task, now); err != nil {
				return err
			}
		}
		i.private.Grants[g.Key()] = g
		return nil
	})
}
func (i *GameInstance) removeGrant(key string) {
	delete(i.private.Grants, key)
	_ = i.tasks.Cancel(expiryPrefix + key)
}
func (i *GameInstance) Revoke(viewer, target string, source visibility.Source) error {
	return i.privateEdit(viewer, func(time.Time) error {
		key := (visibility.Grant{Viewer: viewer, Target: target, Source: source}).Key()
		if _, ok := i.private.Grants[key]; !ok {
			return ErrInvalidState
		}
		i.removeGrant(key)
		return nil
	})
}
func (i *GameInstance) stopPlayer(user string, at time.Time) error {
	if err := i.releaseMarket(user, true, at); err != nil {
		return err
	}
	if i.ally(user) != "" {
		k := i.knowledge[user]
		k.Revision++
		i.knowledge[user] = k
	}
	for viewer, target := range i.private.Watching {
		if user == target || user == viewer {
			delete(i.private.Watching, viewer)
		}
	}
	_ = i.tasks.Cancel(shieldPrefix + user)
	if err := i.releaseControls(user, at); err != nil {
		return err
	}
	for id, m := range i.private.Battles.Active {
		if m.Index(user) >= 0 {
			if m.Kind == "siege" {
				if err := i.baseChanged(m.Sides[1].User); err != nil {
					return err
				}
			}
			delete(i.private.Battles.Active, id)
			_ = i.tasks.Cancel(battlePrefix + id)
		}
	}
	_ = i.tasks.Cancel(productionPrefix + user)
	_ = i.tasks.Cancel(consumptionPrefix + user)
	delete(i.private.Consumption, user)
	delete(i.private.Production, user)
	for n, w := range i.private.Events.Sites {
		if w.OwnerID == user {
			i.board.Tiles[n].Occupant = tile.Worker{}
			delete(i.private.Events.Sites, n)
			if err := i.staffingChange(n, at, false); err != nil {
				return err
			}
		}
	}
	_ = i.tasks.Cancel(explorationPrefix + user)
	_ = i.tasks.Cancel(waterPrefix + user)
	delete(i.private.Exploration, user)
	if s := i.gameplay[user]; s.Status() == player.Eliminated && s.BaseHP() == 0 {
		if score := i.score(user); score != nil {
			score.endFamine(at)
		}
		if err := s.ClearEliminated(); err != nil {
			return err
		}
		i.gameplay[user] = s
		i.private.Life[user] = life{}
		i.private.Wallets[user] = Wallet{}
		if _, ok := i.board.WaterWorkers[user]; ok {
			i.board.WaterWorkers = maps.Clone(i.board.WaterWorkers)
			delete(i.board.WaterWorkers, user)
		}
	}
	_ = i.tasks.Cancel(incomePrefix + user)
	for key, g := range i.private.Grants {
		if g.Viewer == user || g.Target == user {
			i.removeGrant(key)
		}
	}
	return nil
}

func (i *GameInstance) restorePrivate(saved *privateState, defaults config.Rules, now time.Time) error {
	if saved == nil {
		i.private = newPrivate(defaults)
		i.private.Consumption = nil
		i.private.Life = nil
		i.private.Exploration = nil
		for user := range i.players {
			if err := i.initWallet(user, now); err != nil {
				return err
			}
		}
	} else {
		i.private = *saved
	}
	p := i.private
	if p.Rules.InitialFood < 0 || p.Rules.Interval < time.Millisecond || p.Rules.Amount < 0 || p.Wallets == nil || p.Grants == nil || len(p.Wallets) != len(i.players) || p.Revision == math.MaxUint64 {
		return ErrInvalidState
	}
	// Missing technology is the Lv.0 state of pre-7A saves. Never
	// replay upgrade costs or invoke effect providers during recovery.
	for u, state := range p.Technologies {
		if _, ok := i.players[u]; !ok || !state.Valid() {
			return ErrInvalidState
		}
	}
	for u, v := range p.Watching {
		if !i.canWatch(u, v) {
			return ErrInvalidState
		}
	}
	if err := i.validateLineup(); err != nil {
		return err
	}
	if err := i.restoreContacts(); err != nil {
		return err
	}
	expected := map[string]bool{}
	if err := i.restoreExploration(now, expected); err != nil {
		return err
	}
	if err := i.restoreEvents(expected); err != nil {
		return err
	}
	if err := i.restoreProduction(now, expected); err != nil {
		return err
	}
	if err := i.restoreConsumption(now, expected); err != nil {
		return err
	}
	if err := i.restoreLife(now, expected, p.Consumption == nil); err != nil {
		return err
	}
	if err := i.restoreControls(expected); err != nil {
		return err
	}
	if err := i.restoreSieges(expected); err != nil {
		return err
	}
	if err := i.restoreMarket(expected); err != nil {
		return err
	}
	if err := i.restoreBattles(expected); err != nil {
		return err
	}
	for user := range i.players {
		w, ok := p.Wallets[user]
		if !ok || !w.Resources.Valid() || !w.Recruitment.Valid() {
			return ErrInvalidState
		}
		if i.gameplay[user].Status() != player.Active {
			continue
		}
		id := incomePrefix + user
		t, ok := i.tasks.Get(id)
		if !ok || t.Type != "recruitment" || !t.Recurring || t.OwnerType != scheduler.Player || t.OwnerID != user || t.Interval < time.Millisecond {
			return ErrInvalidState
		}
		expected[id] = true
	}
	for key, g := range p.Grants {
		if !g.Valid() || g.Key() != key || i.gameplay[g.Viewer].Status() != player.Active || i.gameplay[g.Target].Status() != player.Active {
			return ErrInvalidState
		}
		if g.Expires.IsZero() {
			continue
		}
		id := expiryPrefix + key
		t, ok := i.tasks.Get(id)
		if !ok || t.Type != "visibility" || t.Recurring || t.OwnerType != scheduler.Player || t.OwnerID != g.Viewer || !t.Due.Equal(g.Expires) {
			return ErrInvalidState
		}
		expected[id] = true
	}
	for _, t := range i.tasks.Snapshot() {
		if reserved(t.ID) && !expected[t.ID] {
			return ErrInvalidState
		}
	}
	return nil
}

func (i *GameInstance) GetRecruitmentProgress(user string) (float64, error) {
	return i.GetProgress(incomePrefix + user)
}
func (i *GameInstance) ResolvePermissions(viewer, target string) visibility.Mask {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if _, ok := i.players[viewer]; !ok {
		return 0
	}
	if _, ok := i.players[target]; !ok {
		return 0
	}
	return i.private.Grants.Allowed(viewer, target, time.Now())
}
func (i *GameInstance) CanView(viewer, target string, fields visibility.Mask) bool {
	return fields != 0 && i.ResolvePermissions(viewer, target)&fields == fields
}
func (i *GameInstance) revokeSource(viewer string, source visibility.Source) {
	for key, g := range i.private.Grants {
		if g.Viewer == viewer && g.Source == source {
			i.removeGrant(key)
		}
	}
}
func (i *GameInstance) RevokeBySource(viewer string, source visibility.Source) error {
	return i.privateEdit(viewer, func(time.Time) error { i.revokeSource(viewer, source); return nil })
}
