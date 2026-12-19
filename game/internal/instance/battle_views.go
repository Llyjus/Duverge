package instance

import (
	"maps"
	"slices"
	"strings"
)

func (i *GameInstance) battleFields(user string, fields map[string]any) {
	state := i.private.Battles
	var windows, results []map[string]any
	for _, id := range slices.Sorted(maps.Keys(state.Active)) {
		m := state.Active[id]
		j := m.Index(user)
		if j < 0 {
			continue
		}
		side := m.Sides[j]
		ids := make([]string, len(side.IDs))
		for k, cid := range side.IDs {
			ids[k] = strings.TrimPrefix(cid, user+":")
		}
		power, _ := i.army(side, id)
		window := map[string]any{"battle_id": id, "kind": m.Kind, "opponent": m.Sides[1-j].User,
			"due_unix_ms": m.Due.UnixMilli(), "character_ids": ids, "power": power,
			"confirmed": side.Confirmed, "attacker": j == 0 && m.Kind == "siege"}
		if n, ok := i.contestCell(id); ok {
			p, _ := i.knowledge[user].Fog.Relative(i.position(n))
			window["x"], window["y"] = p.X, p.Y
		}
		windows = append(windows, window)
	}
	for _, r := range state.Recent {
		j := slices.Index(r.Users[:], user)
		if j < 0 {
			continue
		}
		result := map[string]any{"battle_id": r.ID, "kind": r.Kind, "opponent": r.Users[1-j], "winner": r.Winner,
			"losses": r.Losses[j], "power": r.Power[j], "ended_unix_ms": r.At.UnixMilli()}
		if r.Kind == "siege" {
			result["loot"] = r.Loot
			result["attacker"] = j == 0
		}
		results = append(results, result)
	}
	if len(windows) > 0 {
		fields["battles"] = windows
	}
	if len(results) > 0 {
		fields["battle_results"] = results
	}
}
