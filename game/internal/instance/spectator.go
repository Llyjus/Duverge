package instance

import (
	"encoding/json"
	"game/internal/player"
	"math"
	"time"
)

type Elimination struct {
	User   string `json:"user_id"`
	Killer string `json:"killer_id"`
	At     int64  `json:"at_unix_ms"`
}

func (i *GameInstance) canWatch(user, target string) bool {
	l := i.private.Lineup
	return i.gameplay[user].Status() == player.Eliminated && i.gameplay[target].Status() == player.Active &&
		(l.Mode == "solo" || l.Partner(user) == target && target != "")
}

func (i *GameInstance) Spectate(gateway, user string, seq uint64, kind string, data []byte) (Update, error) {
	var args map[string]json.RawMessage
	var target string
	if len(data) > 1024 || json.Unmarshal(data, &args) != nil || args == nil {
		return Update{}, ErrInvalidState
	}
	switch kind {
	case "spectate":
		if len(args) != 1 || json.Unmarshal(args["target_id"], &target) != nil || target == "" {
			return Update{}, ErrInvalidState
		}
	case "stopSpectating":
		if len(args) != 0 {
			return Update{}, ErrInvalidState
		}
	default:
		return Update{}, ErrInvalidState
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	p := i.players[user]
	if !i.acceptsInput() || gateway == "" || p.Gateway != gateway || seq == 0 || seq != p.Sequence+1 || i.revision == math.MaxUint64 || i.gameplay[user].Status() != player.Eliminated {
		return Update{}, ErrInvalidState
	}
	err := i.transact(user, time.Now(), func(time.Time) error {
		if target != "" && !i.canWatch(user, target) {
			return ErrInvalidState
		}
		if i.private.Watching == nil {
			i.private.Watching = map[string]string{}
		}
		if target == "" {
			delete(i.private.Watching, user)
		} else {
			i.private.Watching[user] = target
		}
		p.Sequence = seq
		i.players[user] = p
		i.revision++
		return nil
	})
	if err != nil {
		return Update{}, err
	}
	return i.snapshotPlayers(), nil
}

// Use the target's own projections. Nothing here changes grants, discovery
// or the identity used to route the envelope.
func (i *GameInstance) publishSpectator(d *dispatch, user string, sent map[string][2]uint64) {
	i.mu.RLock()
	session, ok := d.ready[user]
	key := [2]uint64{session, i.private.Revision}
	if !ok || !i.acceptsInput() || sent[user] == key || i.gameplay[user].Status() != player.Eliminated {
		i.mu.RUnlock()
		return
	}
	gateway := i.players[user].Gateway
	target := i.private.Watching[user]
	out := map[string]any{"viewer_id": user, "revision": key[1], "watching_id": ""}
	if i.canWatch(user, target) {
		now := time.Now()
		out["watching_id"] = target
		out["view"] = i.viewLocked(target, target, now).Fields
		out["map"] = i.teamMap(target, i.knowledge[target])
		out["exploration"], _ = i.explorationViewLocked(target, session, now)
		out["survival"], _ = i.survivalViewLocked(target, session, now)
		prod, p, c := i.productionFields(target)
		remainingTimes(p, c, now.UnixMilli())
		out["production"] = prod
	}
	i.mu.RUnlock()
	raw, err := json.Marshal(out)
	i.mu.RLock()
	valid := d.ready[user] == session && i.private.Revision == key[1] && i.acceptsInput()
	i.mu.RUnlock()
	if err == nil && valid {
		d.send(Delivery{gateway, i.id, user, "spectatorUpdate", raw})
		sent[user] = key
	}
}
