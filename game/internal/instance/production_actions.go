package instance

import (
	"game/internal/fog"
	"game/internal/player"
	"game/internal/production"
	"game/internal/tile"
	"math"
)

func (i *GameInstance) ProductionAction(gateway, user string, seq uint64, kind string, payload []byte) (Update, error) {
	a, err := production.ParseAction(kind, payload)
	if err != nil {
		return Update{}, ErrInvalidState
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	route := i.players[user]
	if !i.acceptsInput() || gateway == "" || route.Gateway != gateway || i.gameplay[user].Status() != player.Active || seq == 0 || seq != route.Sequence+1 || i.revision == math.MaxUint64 {
		return Update{}, ErrInvalidState
	}
	f := i.knowledge[user].Fog
	from, validFrom := f.Absolute(a.From)
	to, validTo := f.Absolute(a.To)
	if !validFrom || !validTo {
		return Update{}, ErrInvalidState
	}
	e := siteEdit{from: from, to: to, sequence: seq}
	switch kind {
	case "assignProduction":
		e.kind = siteAssign
		e.id = user + ":" + a.ID
	case "replaceProduction":
		e.kind = siteReplace
		e.id = user + ":" + a.ID
	case "recallProduction":
		e.kind = siteRecall
	case "transferProduction":
		e.kind = siteTransfer
	case "swapProduction":
		e.kind = siteSwap
	}
	if i.editSiteLocked(user, e) != nil {
		return Update{}, ErrInvalidState
	}
	return i.snapshotPlayers(), nil
}

// A worker change affects the public tile only when its occupied bit flips.
func (i *GameInstance) occupancyChanged(before map[int]tile.Worker) error {
	after := i.private.Events.Sites
	for u, k := range i.knowledge {
		changed := func(a, b map[int]tile.Worker) bool {
			for n := range a {
				if _, ok := b[n]; !ok && k.Fog.Knowledge(i.position(n)) == fog.Scouted {
					return true
				}
			}
			return false
		}
		if changed(before, after) || changed(after, before) {
			if k.Revision == math.MaxUint64 {
				return ErrInvalidState
			}
			k.Revision++
			i.knowledge[u] = k
		}
	}
	return nil
}
