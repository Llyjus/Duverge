package instance

import (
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
	e := siteEdit{from: from, to: to, sequence: seq, revision: a.Revision}
	switch kind {
	case "contestResource":
		e.kind = siteContest
		e.id = user + ":" + a.ID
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

// Restore both sides, including transfers committed during a scheduler batch.
func (i *GameInstance) restoreOccupants(before map[int]tile.Worker) {
	for n := range i.private.Events.Sites {
		i.board.Tiles[n].Occupant = before[n]
	}
	for n, w := range before {
		i.board.Tiles[n].Occupant = w
	}
}
