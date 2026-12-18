package instance

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"game/internal/maptheme"
	"game/internal/tile"
	"game/internal/world"
	"maps"
	"slices"
)

// Mutable changes are checkpointed separately from the generation recipe.
// Neither the seed nor the absolute spawn coordinates belong in client snapshots.
type worldRecord struct {
	Version int
	Seed    int64
	Config  world.Config
	Slots   map[string]int
}

func (i *GameInstance) initWorld(saved *worldRecord) error {
	if len(i.players) > MaxPlayers {
		return ErrFull
	}
	if saved == nil {
		var b [8]byte
		rand.Read(b[:])
		saved = &worldRecord{1, int64(binary.LittleEndian.Uint64(b[:])), world.DefaultConfig(), map[string]int{}}
		// Older saves had no spawn slots. Use a stable ordering for migration.
		for slot, user := range slices.Sorted(maps.Keys(i.players)) {
			saved.Slots[user] = slot
		}
	}
	if saved.Version != 1 || len(saved.Slots) != len(i.players) {
		return errors.New("invalid world record")
	}
	var seen [MaxPlayers]bool
	for user := range i.players {
		slot, ok := saved.Slots[user]
		if !ok || slot < 0 || slot >= len(i.players) || seen[slot] {
			return errors.New("invalid spawn slot")
		}
		seen[slot] = true
	}
	if saved.Slots == nil {
		saved.Slots = map[string]int{}
	}
	board, err := world.Generate(saved.Seed, saved.Config)
	if err != nil {
		return err
	}
	i.knowledge = make(map[string]personalMap)
	i.board = board
	i.worldRecord = saved
	return nil
}

// MapPreview does not admit a player or lock a loadout.
func (i *GameInstance) MapPreview(room string) ([]byte, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	if room == "" || i.roomID != room || !i.acceptsInput() {
		return nil, ErrInvalidState
	}
	return json.Marshal(struct {
		Theme maptheme.ID `json:"map_theme"`
		Name  string      `json:"map_theme_zh"`
	}{i.board.Theme, i.board.Theme.Chinese()})
}

// BasePosition is for trusted simulation code only.
func (i *GameInstance) BasePosition(user string) (tile.Position, bool) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	slot, ok := i.worldRecord.Slots[user]
	if !ok {
		return tile.Position{}, false
	}
	return i.board.Bases[slot], true
}
