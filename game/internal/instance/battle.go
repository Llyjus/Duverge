package instance

import (
	"game/internal/battle"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/visibility"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"
)

// Equal-time provision and water decisions precede the battle deadline.
const battlePrefix = "game/window/"
const DefaultBattleWindow = 10 * time.Second
const battleHistory = 32

type battleState struct {
	Serial uint64
	Active map[string]battle.Match
	Recent []BattleResult
}
type BattleResult struct {
	Loot     economy.Inventory
	ID, Kind string
	Users    [2]string
	Power    [2]character.Points
	Losses   [2]int
	Winner   string
	At       time.Time
}

// StartBattle is for trusted contest and siege rules. Clients may only
// respond to an existing window. Side zero is the attacker in a siege.
func (i *GameInstance) StartBattle(kind, a, b string, window time.Duration) (string, error) {
	if window == 0 {
		window = DefaultBattleWindow
	}
	if window < time.Millisecond {
		return "", ErrInvalidState
	}
	var id string
	err := i.privateEdit(a, func(now time.Time) error {
		var err error
		id, err = i.startBattleLocked(kind, a, b, window, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (i *GameInstance) BattleResult(id string) (BattleResult, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	for _, r := range i.private.Battles.Recent {
		if r.ID == id {
			return r, true
		}
	}
	return BattleResult{}, false
}

func (i *GameInstance) canDeploy(user, kind string, attacker bool) bool {
	permissions := i.private.Life[user].Permissions()
	if kind == "contest" {
		return permissions.Contest
	}
	if attacker {
		return permissions.Attack
	}
	return permissions.Defense
}

func (i *GameInstance) battleLocked(id string) bool {
	for _, m := range i.private.Battles.Active {
		if slices.Contains(m.Sides[0].IDs, id) || slices.Contains(m.Sides[1].IDs, id) {
			return true
		}
	}
	return false
}

// A selection is the lock. Roster status stays private to ordinary gameplay
// so a Characters grant cannot disclose an opponent's allocation.
func (i *GameInstance) army(side battle.Side, except string) (character.Points, error) {
	if len(side.IDs) == 0 {
		return 0, nil
	}
	m := i.private.Battles.Active[except]
	if !i.canDeploy(side.User, m.Kind, m.Index(side.User) == 0) {
		return 0, ErrInvalidState
	}
	selected := make(map[string]bool, len(side.IDs))
	for _, id := range side.IDs {
		selected[id] = true
	}
	for key, other := range i.private.Battles.Active {
		j := other.Index(side.User)
		if key == except || j < 0 {
			continue
		}
		for _, cid := range other.Sides[j].IDs {
			if selected[cid] {
				return 0, ErrInvalidState
			}
		}
	}
	var total character.Points
	count := 0
	for _, c := range i.gameplay[side.User].Roster() {
		if selected[c.ID] && c.Template.Profession == character.Military && c.Status == character.Idle {
			total += c.Template.Base + c.Modifier
			count++
		}
	}
	if count != len(side.IDs) {
		return 0, ErrInvalidState
	}
	return total, nil
}

func (i *GameInstance) BattleAction(gateway, user string, seq uint64, kind string, data []byte) (Update, error) {
	id, ids, err := battle.ParseAction(kind, user, data)
	if err != nil {
		return Update{}, ErrInvalidState
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	err = i.transact(user, time.Now(), func(now time.Time) error {
		m, ok := i.private.Battles.Active[id]
		if !ok || m.Index(user) < 0 || !now.Before(m.Due) {
			return ErrInvalidState
		}
		action := map[string]string{"deployBattle": "deploy", "confirmBattle": "confirm", "abandonBattle": "abandon"}[kind]
		if action == "deploy" && !i.canDeploy(user, m.Kind, m.Index(user) == 0) {
			return ErrInvalidState
		}
		next, err := m.Apply(user, action, ids)
		if err != nil {
			return err
		}
		if _, err := i.army(next.Sides[next.Index(user)], id); err != nil {
			return err
		}
		i.private.Battles.Active[id] = next
		if next.Ready() {
			if err := i.tasks.Cancel(battlePrefix + id); err != nil {
				return err
			}
			if err := i.resolveBattle(id, now); err != nil {
				return err
			}
		}
		route.Sequence = seq
		i.players[user] = route
		i.revision++
		return nil
	})
	if err != nil {
		return Update{}, ErrInvalidState
	}
	return i.snapshotPlayers(), nil
}

func (i *GameInstance) resolveBattle(id string, at time.Time) error {
	state := &i.private.Battles
	m, ok := state.Active[id]
	if !ok || (!m.Ready() && !at.Equal(m.Due)) {
		return ErrInvalidState
	}
	r := BattleResult{ID: id, Kind: m.Kind, At: at.UTC()}
	for j, side := range m.Sides {
		power, err := i.army(side, id)
		if err != nil {
			return err
		}
		r.Users[j], r.Power[j], r.Losses[j] = side.User, power, len(side.IDs)
	}
	r.Winner = winner(r.Users, r.Power)
	for _, side := range m.Sides {
		if len(side.IDs) == 0 {
			continue
		}
		u := side.User
		if err := i.accrueFood(u, at); err != nil {
			return err
		}
		s := i.gameplay[u]
		if err := s.RemoveMilitary(side.IDs); err != nil {
			return err
		}
		i.gameplay[u] = s
		food := i.private.Consumption[u]
		food.Characters = maps.Clone(food.Characters)
		for _, cid := range side.IDs {
			delete(food.Characters, cid)
			i.revokeSource(u, visibility.Source{Kind: visibility.Character, ID: cid})
		}
		i.private.Consumption[u] = food
	}
	if n, ok := i.contestCell(id); ok {
		if err := i.settleSite(n, r); err != nil {
			return err
		}
	}
	delete(state.Active, id)
	if r.Kind == "siege" {
		if err := i.settleSiege(&r); err != nil {
			return err
		}
	}
	i.recordFight(r)
	state.Recent = append(slices.Clip(state.Recent), r)
	if len(state.Recent) > battleHistory {
		state.Recent = state.Recent[1:]
	}
	return nil
}

func (i *GameInstance) withdrawBattles(user string) error {
	for id, m := range i.private.Battles.Active {
		if m.Index(user) < 0 {
			continue
		}
		next, err := m.Apply(user, "famine", nil)
		if err != nil {
			return err
		}
		i.private.Battles.Active[id] = next
	}
	return nil
}
func (i *GameInstance) CancelBattle(id string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	m, ok := i.private.Battles.Active[id]
	if !ok || !i.acceptsInput() {
		return ErrInvalidState
	}
	return i.transact(m.Sides[0].User, time.Now(), func(time.Time) error {
		if _, ok := i.private.Battles.Active[id]; !ok {
			return ErrInvalidState
		}
		if n, ok := i.contestCell(id); ok {
			return i.cancelSite(n)
		}
		if m.Kind == "siege" {
			if err := i.baseChanged(m.Sides[1].User); err != nil {
				return err
			}
		}
		delete(i.private.Battles.Active, id)
		return i.tasks.Cancel(battlePrefix + id)
	})
}

func winner(users [2]string, power [2]character.Points) string {
	if power[0] > power[1] {
		return users[0]
	}
	if power[1] > power[0] {
		return users[1]
	}
	return ""
}

func (i *GameInstance) startBattleLocked(kind, a, b string, window time.Duration, now time.Time) (string, error) {
	if i.gameplay[b].Status() != player.Active || a == b || i.private.Lineup.Partner(a) == b {
		return "", ErrInvalidState
	}
	if kind == "siege" {
		if err := i.checkSiege(a, b); err != nil {
			return "", err
		}
		if err := i.baseChanged(b); err != nil {
			return "", err
		}
	}
	if err := i.settleLife(b, now); err != nil {
		return "", err
	}
	state := &i.private.Battles
	if state.Serial == math.MaxUint64 || !i.canDeploy(a, kind, true) {
		return "", ErrInvalidState
	}
	state.Serial++
	id := strconv.FormatUint(state.Serial, 10)
	m, err := battle.New(id, kind, a, b, now.UTC().Add(window))
	if err != nil {
		return "", err
	}
	if state.Active == nil {
		state.Active = map[string]battle.Match{}
	}
	state.Active[id] = m
	return id, i.tasks.Register(scheduler.Task{ID: battlePrefix + id, Type: "battle", OwnerType: scheduler.Battle, OwnerID: id, Interval: window}, now)
}
