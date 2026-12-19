package instance

import (
	"encoding/json"
	"game/internal/fog"
	"game/internal/player"
	"game/internal/tile"
	"time"
)

// A snapshot replaces the entire local map. A patch replaces each listed
// cell and forgets the coordinates in Hidden, including their old balances.
type MapView struct {
	Revision     uint64         `json:"revision"`
	Viewer       string         `json:"viewer_id"`
	Tiles        []fog.TileView `json:"tiles,omitempty"`
	BaseRevision uint64         `json:"base_revision,omitempty"`
	Hidden       []relativeCell `json:"hidden,omitempty"`
}
type relativeCell struct {
	X int `json:"x"`
	Y int `json:"y"`
}
type sentMap struct {
	session uint64
	view    MapView
}

func (i *GameInstance) MapView(user string) (MapView, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	known, ok := i.knowledge[user]
	if !ok || i.gameplay[user].BaseHP() == 0 {
		return MapView{}, false
	}
	return i.teamMap(user, known), true
}

// Keep live control out of fog history and derive ownership for this viewer only.
func (i *GameInstance) mapViewLocked(user string, known personalMap) MapView {
	tiles := known.Fog.Tiles(i.board)
	now := time.Now()
	for j := range tiles {
		v := &tiles[j]
		if v.Knowledge != fog.Scouted {
			continue
		}
		p, ok := known.Fog.Absolute(tile.Position{X: v.X, Y: v.Y})
		if !ok {
			continue
		}
		if v.Building == tile.Base {
			i.baseView(v, p, now)
			continue
		}
		if !v.InfiniteCrop && v.OriginOre == 0 && v.CrystalOre == 0 {
			continue
		}
		state, revision, owner, until := i.controlAt(i.cell(p), now)
		v.Control, v.TileRevision, v.MineOwner = state, revision, owner == user
		if !until.IsZero() {
			v.ProtectedUntil = until.UnixMilli()
		}
	}
	return MapView{Viewer: user, Revision: known.Revision, Tiles: tiles}
}

func mapPatch(prev, now MapView) (string, MapView) {
	if prev.Revision == 0 {
		return "mapSnapshot", now
	}
	old := make(map[relativeCell]fog.TileView, len(prev.Tiles))
	for _, v := range prev.Tiles {
		old[relativeCell{v.X, v.Y}] = v
	}
	patch := MapView{Viewer: now.Viewer, Revision: now.Revision, BaseRevision: prev.Revision}
	for _, v := range now.Tiles {
		key := relativeCell{v.X, v.Y}
		if old[key] != v {
			patch.Tiles = append(patch.Tiles, v)
		}
		delete(old, key)
	}
	if len(old) > 0 {
		for _, v := range prev.Tiles {
			key := relativeCell{v.X, v.Y}
			if _, ok := old[key]; ok {
				patch.Hidden = append(patch.Hidden, key)
			}
		}
		return "fogUpdate", patch
	}
	if len(patch.Tiles) == 0 {
		return "", MapView{}
	}
	return "mapUpdate", patch
}

// Compare against the last dispatched view, not the last individual edit.
// Coalesced changes can span several revisions. Rejoins reset the baseline.
func (i *GameInstance) publishMap(d *dispatch, user string, sent map[string]sentMap) {
	i.mu.RLock()
	session, ok := d.ready[user]
	prev := sent[user]
	if prev.session != session {
		prev = sentMap{}
	}
	known := i.knowledge[user]
	if i.gameplay[user].Status() == player.Eliminated || !ok || i.teamMapRevision(user) == prev.view.Revision || !i.acceptsInput() {
		i.mu.RUnlock()
		return
	}
	gateway := i.players[user].Gateway
	now := i.teamMap(user, known)
	i.mu.RUnlock()
	topic, patch := mapPatch(prev.view, now)
	if topic == "" {
		return
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return
	}
	i.mu.RLock()
	current, active := d.ready[user]
	valid := i.gameplay[user].Status() != player.Eliminated && active && current == session && i.teamMapRevision(user) == now.Revision && i.acceptsInput()
	i.mu.RUnlock()
	if valid {
		d.send(Delivery{gateway, i.id, user, topic, raw})
		sent[user] = sentMap{session, now}
	}
}
