package entity

import (
	"slices"
	"strconv"
	"strings"
)

const Searching = "searching"
const Matched = "matched"

func (r Room) QueueKey() string {
	// Two-player parties can require one seat on each side or two together.
	shape := strconv.Itoa(len(r.UserIDs))
	if r.Mode == Duo && len(r.UserIDs) == 2 && r.count(1) == 1 {
		shape = "split"
	}
	return "search:" + r.Kind + ":" + r.Mode + ":" + shape
}
func (r Room) ValidParty() bool {
	if r.RoomID == "" || r.Kind != Match && r.Kind != Ranked && r.Kind != League || r.Mode != Solo && r.Mode != Duo ||
		len(r.UserIDs) == 0 || int64(len(r.UserIDs)) > capacity(r.Kind, r.Mode) ||
		len(r.Prepared) != len(r.UserIDs) || !slices.Contains(r.UserIDs, r.HosterID) {
		return false
	}
	if r.Kind == League && r.Mode == Duo && (len(r.UserIDs) != 2 || r.count(1) == 1) {
		return false
	}
	seen := map[string]bool{}
	for _, u := range r.UserIDs {
		if strings.TrimSpace(u) == "" || seen[u] || !slices.Contains(r.Prepared, u) {
			return false
		}
		seen[u] = true
		if r.Mode == Duo && (r.Teams[u] != 1 && r.Teams[u] != 2 || r.count(r.Teams[u]) > 2) {
			return false
		}
	}
	return true
}

// Pack whole parties, preserving who chose to play together. Team labels
// are local to a party and may be flipped as a pair when filling a match.
func Assemble(host Room, candidates []Room) (Room, bool) {
	if !host.ValidParty() {
		return Room{}, false
	}
	var try func(Room, int) (Room, bool)
	try = func(out Room, start int) (Room, bool) {
		if len(out.UserIDs) == 4 {
			return out, true
		}
		for j := start; j < len(candidates); j++ {
			p := candidates[j]
			if p.Status != Searching || p.Kind != host.Kind || p.Mode != host.Mode || !p.ValidParty() || len(out.UserIDs)+len(p.UserIDs) > 4 {
				continue
			}
			for flip := 0; flip <= 1; flip++ {
				if flip == 1 && (out.Mode == Solo || len(out.UserIDs) == 0) {
					break
				}
				next := out
				next.UserIDs = slices.Clone(out.UserIDs)
				next.Parties = slices.Clone(out.Parties)
				if out.Mode == Duo {
					next.Teams = map[string]int32{}
					for k, v := range out.Teams {
						next.Teams[k] = v
					}
				}
				ok := true
				for _, u := range p.UserIDs {
					if slices.Contains(next.UserIDs, u) {
						ok = false
						break
					}
					if out.Mode == Duo {
						team := p.Teams[u]
						if flip == 1 {
							team = 3 - team
						}
						if next.count(team) >= 2 {
							ok = false
							break
						}
						next.Teams[u] = team
					}
					next.UserIDs = append(next.UserIDs, u)
				}
				if !ok {
					continue
				}
				next.Parties = append(next.Parties, p)
				if result, ok := try(next, j+1); ok {
					return result, true
				}
			}
		}
		return Room{}, false
	}
	out := Room{RoomID: host.RoomID, Kind: host.Kind, Mode: host.Mode, HosterID: host.HosterID, MaximumSize: 4, Status: RoomStatusInGame, UserIDs: host.UserIDs, Teams: host.Teams, Parties: []Room{host}}
	return try(out, 0)
}
