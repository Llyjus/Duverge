package instance

import (
	"game/internal/battle"
	"game/internal/character"
	"game/internal/economy"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/scheduler"
	"game/internal/settlement"
	"game/internal/tile"
	"math"
	"strings"
	"time"
)

const shieldPrefix = "game/base-protection/"
const baseProtection = time.Minute

func (i *GameInstance) baseOwner(pos tile.Position) string {
	for user, slot := range i.worldRecord.Slots {
		if i.board.Bases[slot] == pos {
			return user
		}
	}
	return ""
}
func (i *GameInstance) underAttack(user string) bool {
	for _, m := range i.private.Battles.Active {
		if m.Kind == "siege" && m.Sides[1].User == user {
			return true
		}
	}
	return false
}

func (i *GameInstance) AttackBase(gateway, user string, seq uint64, data []byte) (Update, error) {
	rel, err := battle.ParseAttack(data)
	if err != nil {
		return Update{}, ErrInvalidState
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	pos, ok := i.knowledge[user].Fog.Absolute(rel)
	if !ok {
		return Update{}, ErrInvalidState
	}
	err = i.transact(user, time.Now(), func(now time.Time) error {
		if _, e := i.startBattleLocked("siege", user, i.baseOwner(pos), DefaultBattleWindow, now); e != nil {
			return e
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

func (i *GameInstance) checkSiege(a, b string) error {
	slot, ok := i.worldRecord.Slots[b]
	if !ok || i.knowledge[a].Fog.Knowledge(i.board.Bases[slot]) != fog.Scouted || i.underAttack(b) {
		return ErrInvalidState
	}
	if _, protected := i.tasks.Get(shieldPrefix + b); protected {
		return ErrInvalidState
	}
	for _, c := range i.gameplay[a].Roster() {
		if c.Template.Profession == character.Military && c.Status == character.Idle && !i.battleLocked(c.ID) && !i.offered(c.ID) {
			return nil
		}
	}
	return ErrInvalidState
}

func (i *GameInstance) baseChanged(user string) error {
	p := i.board.Bases[i.worldRecord.Slots[user]]
	for viewer, k := range i.knowledge {
		if k.Fog.Knowledge(p) != fog.Scouted {
			continue
		}
		if k.Revision == math.MaxUint64 {
			return ErrInvalidState
		}
		k.Revision++
		i.knowledge[viewer] = k
	}
	return nil
}

func (i *GameInstance) baseView(v *fog.TileView, p tile.Position, now time.Time) {
	u := i.baseOwner(p)
	if u == "" {
		return
	}
	switch {
	case i.gameplay[u].BaseHP() == 0:
		v.BaseStatus = "destroyed"
	case i.underAttack(u):
		v.BaseStatus = "under_attack"
	default:
		v.BaseStatus = "normal"
		if t, ok := i.tasks.Get(shieldPrefix + u); ok && now.Before(t.Due) {
			v.BaseStatus = "protected"
			v.ProtectedUntil = t.Due.UnixMilli()
		}
	}
}

// Caller already removed both armies. HP, wallets, protection, elimination
// and the battle record commit together under the same rollback boundary.
func (i *GameInstance) settleSiege(r *BattleResult) error {
	a, b := r.Users[0], r.Users[1]
	defender := i.gameplay[b]
	damage := settlement.Damage(max(0, r.Power[0]-defender.BaseDefense()), r.Power[1], defender.BaseHP())
	if err := defender.DamageBase(damage); err != nil {
		return err
	}
	destroyed := defender.BaseHP() == 0
	if damage > 0 || destroyed {
		if err := i.releaseMarket(b, destroyed, r.At); err != nil {
			return err
		}
	}
	from, to := i.private.Wallets[b], i.private.Wallets[a]
	r.Loot = settlement.Loot(from.Resources, damage, destroyed)
	for j, q := range r.Loot {
		if q == 0 {
			continue
		}
		id := economy.ID(j + 1)
		if err := from.Resources.Spend(id, q); err != nil {
			return err
		}
		if id == economy.Food {
			if err := to.creditFood(q); err != nil {
				return err
			}
		} else if err := to.Resources.Add(id, q); err != nil {
			return err
		}
	}
	i.gameplay[b] = defender
	i.private.Wallets[b], i.private.Wallets[a] = from, to
	if err := i.syncFood(a, r.At); err != nil {
		return err
	}
	if destroyed {
		i.private.Eliminations = append(i.private.Eliminations[:len(i.private.Eliminations):len(i.private.Eliminations)], Elimination{b, a, r.At.UnixMilli()})
		if err := i.stopPlayer(b, r.At); err != nil {
			return err
		}
	} else {
		task := scheduler.Task{ID: shieldPrefix + b, Type: "base-protection", OwnerType: scheduler.Player, OwnerID: b, Interval: baseProtection}
		if err := i.tasks.Register(task, r.At); err != nil {
			return err
		}
	}
	return i.baseChanged(b)
}

func (i *GameInstance) restoreSieges(expected map[string]bool) error {
	targets := map[string]bool{}
	for _, m := range i.private.Battles.Active {
		if m.Kind != "siege" {
			continue
		}
		b := m.Sides[1].User
		if targets[b] {
			return ErrInvalidState
		}
		targets[b] = true
	}
	for _, t := range i.tasks.Snapshot() {
		b, ok := strings.CutPrefix(t.ID, shieldPrefix)
		if !ok {
			continue
		}
		if targets[b] || i.gameplay[b].Status() != player.Active || t.Type != "base-protection" || t.OwnerType != scheduler.Player || t.OwnerID != b || t.Interval != baseProtection || t.Cycle != baseProtection || t.BaseInterval != baseProtection || t.Paused || t.Recurring {
			return ErrInvalidState
		}
		expected[t.ID] = true
	}
	return nil
}

func (i *GameInstance) SetBaseStats(user string, capacity int, defense character.Points) error {
	return i.editPlayer(user, func(s *player.State) error { return s.SetBaseStats(capacity, defense) })
}
func (i *GameInstance) RepairBase(user string, amount int) error {
	return i.editPlayer(user, func(s *player.State) error { return s.RepairBase(amount) })
}
