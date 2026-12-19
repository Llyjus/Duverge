package instance

import (
	"encoding/json"
	"errors"
	"game/internal/fog"
	"game/internal/loadout"
	"game/internal/player"
	"game/internal/scheduler"
	"time"
)

type Player struct {
	Gateway  string `json:"-"`
	X        int64  `json:"x"`
	Y        int64  `json:"y"`
	Sequence uint64 `json:"sequence"`
}
type Update struct {
	Revision uint64
	State    []byte
	Targets  map[string][]string
}

func (i *GameInstance) Join(gateway, room, user string) (Update, error) {
	return i.JoinWithLoadout(gateway, room, user, loadout.Default())
}

// JoinWithLoadout uses a trusted locked preset only on first admission.
func (i *GameInstance) JoinWithLoadout(gateway, room, user string, preset loadout.Locked) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.private.Draft != nil {
		return i.joinDraft(gateway, room, user)
	}
	return i.joinLocked(gateway, room, user, preset, false)
}
func (i *GameInstance) joinLocked(gateway, room, user string, preset loadout.Locked, seeding bool) (Update, error) {
	if !i.acceptsInput() || room == "" || i.roomID != room || gateway == "" && !seeding || user == "" || len(user) > 128 || i.private.Lineup.Mode != "" && i.private.Lineup.Team(user) == 0 {
		return Update{}, errors.New("invalid player, room or instance")
	}
	if i.players == nil {
		i.players = make(map[string]Player)
	}
	now := time.Now()
	if err := i.flushResources(now); err != nil {
		return Update{}, err
	}
	p, ok := i.players[user]
	oldGameplay := i.gameplay[user]
	old := p
	oldMap := i.knowledge[user]
	prev, queue := i.private.clone(), i.tasks.Snapshot()
	if !ok {
		if len(i.players) >= MaxPlayers {
			return Update{}, ErrFull
		}
		state, err := player.New(user, preset)
		if err != nil {
			return Update{}, err
		}
		if !i.board.Theme.AllowsHero(preset.Hero().ID) {
			return Update{}, errors.New("hero unavailable on this map")
		}
		known, err := fog.New(i.board, user, i.board.Bases[len(i.players)])
		if err != nil {
			return Update{}, err
		}
		i.gameplay[user] = state
		if err := i.initWallet(user, now); err != nil {
			delete(i.gameplay, user)
			return Update{}, err
		}
		i.knowledge[user] = personalMap{Revision: 1, Fog: known}
		i.worldRecord.Slots[user] = len(i.players)
		i.revision++
	}
	var err error
	if !ok {
		err = i.initExploration(user, now)
		if err == nil {
			err = i.initLife(user, now)
			if err == nil {
				err = i.initConsumption(user, now)
			}
		}
	}
	if err == nil {
		err = i.settleLife(user, now)
	}
	if err == nil {
		p.Gateway = gateway
		i.players[user] = p
		err = i.commitPrivate()
	}
	if err != nil {
		i.private = prev
		i.tasks, _ = scheduler.Restore(queue)
		if ok {
			i.gameplay[user] = oldGameplay
			i.players[user] = old
			i.knowledge[user] = oldMap
		} else {
			delete(i.knowledge, user)
			delete(i.worldRecord.Slots, user)
			delete(i.players, user)
			delete(i.gameplay, user)
			i.revision--
		}
		return Update{}, err
	}
	if i.dispatch != nil {
		delete(i.dispatch.ready, user)
	}
	return i.snapshotPlayers(), nil
}

// Move uses integer steps. The server owns position and rejects gaps and replay.
func (i *GameInstance) Move(gateway, user string, seq uint64, kind string, data []byte) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	p, ok := i.players[user]
	if !i.acceptsInput() || !ok || p.Gateway != gateway {
		return Update{}, errors.New("join required")
	}
	if err := i.flushResources(time.Now()); err != nil {
		return Update{}, err
	}
	if i.gameplay[user].Status() != player.Active {
		return Update{}, errors.New("join required")
	}
	if seq == 0 || seq != p.Sequence+1 {
		return Update{}, errors.New("unexpected sequence")
	}
	var step struct {
		DX int64 `json:"dx"`
		DY int64 `json:"dy"`
	}
	if kind != "move" || len(data) > 256 || json.Unmarshal(data, &step) != nil || step.DX < -1 || step.DX > 1 || step.DY < -1 || step.DY > 1 || (step.DX == 0 && step.DY == 0) {
		return Update{}, errors.New("invalid move")
	}
	oldGameplay := i.gameplay[user]
	old := p
	p.X += step.DX
	p.Y += step.DY
	p.Sequence = seq
	i.players[user] = p
	i.revision++
	if err := i.persistLocked(); err != nil {
		i.gameplay[user] = oldGameplay
		i.players[user] = old
		i.revision--
		return Update{}, err
	}
	return i.snapshotPlayers(), nil
}

// Construct an immutable client snapshot under the instance lock.
func (i *GameInstance) snapshotPlayers() Update {
	i.updatedAt = time.Now().UTC()
	targets := map[string][]string{}
	for user, p := range i.players {
		if p.Gateway != "" {
			targets[p.Gateway] = append(targets[p.Gateway], user)
		}
	}
	data, _ := json.Marshal(struct {
		Revision uint64            `json:"revision"`
		EndsAt   int64             `json:"ends_at_unix_ms,omitempty"`
		Players  map[string]Player `json:"players"`
	}{i.revision, i.endsAtMillis(), i.players})
	return Update{i.revision, data, targets}
}

// Reconnect returns an authoritative snapshot without creating a player,
// advancing the game clock or resetting the last accepted action sequence.
func (i *GameInstance) Reconnect(gateway, user string) (Update, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.private.Draft != nil {
		return i.joinDraft(gateway, i.roomID, user)
	}
	p, ok := i.players[user]
	if !ok || gateway == "" || !i.acceptsInput() {
		return Update{}, errors.New("no active player to resume")
	}
	if err := i.transact(user, time.Now(), func(time.Time) error {
		p.Gateway = gateway
		i.players[user] = p
		return nil
	}); err != nil {
		return Update{}, err
	}
	if i.dispatch != nil {
		delete(i.dispatch.ready, user)
	}
	return i.snapshotPlayers(), nil
}
