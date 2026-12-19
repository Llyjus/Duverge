package entity

import (
	"slices"
	"strings"
)

func (r *Room) AddMember(user string, team int32) error {
	if user == "" || slices.Contains(r.UserIDs, user) || r.Status != RoomStatusWaiting || int64(len(r.UserIDs)) >= r.MaximumSize {
		return ErrLobby
	}
	r.Defaults()
	if r.Mode == Solo && team != 0 {
		return ErrLobby
	}
	if r.Kind == League {
		if !slices.Contains(r.Invites, user) {
			return ErrLobby
		}
		if team != 0 && team != r.Teams[r.HosterID] {
			return ErrLobby
		}
		team = r.Teams[r.HosterID]
	}
	if r.Mode == Duo {
		if team == 0 {
			team = 1
			if r.count(1) > r.count(2) {
				team = 2
			}
		}
		if team < 1 || team > 2 || r.count(team) >= 2 {
			return ErrLobby
		}
		if r.Teams == nil {
			r.Teams = map[string]int32{}
		}
		r.Teams[user] = team
	}
	r.UserIDs = append(r.UserIDs, user)
	r.Invites = nil
	return nil
}
func (r *Room) count(team int32) int {
	n := 0
	for _, u := range r.UserIDs {
		if r.Teams[u] == team {
			n++
		}
	}
	return n
}
func (r *Room) clearConsent(u string) {
	r.Prepared = slices.DeleteFunc(r.Prepared, func(v string) bool { return v == u })
	for from, to := range r.Swaps {
		if from == u || to == u {
			delete(r.Swaps, from)
		}
	}
}
func (r *Room) ForgetMember(user string) {
	r.clearConsent(user)
	delete(r.Teams, user)
	if user == r.HosterID {
		r.Invites = nil
		if len(r.UserIDs) > 0 {
			r.HosterID = r.UserIDs[0]
		}
	}
}
func (r *Room) teamAction(user, action, target string, team int32) error {
	if r.Mode != Duo {
		return ErrLobby
	}
	if action == "inviteTeammate" || action == "revokeInvite" {
		if r.Kind != League || user != r.HosterID || len(r.UserIDs) != 1 || team != 0 || strings.TrimSpace(target) == "" || len(target) > 128 || user == target {
			return ErrLobby
		}
		if action == "revokeInvite" {
			if !slices.Contains(r.Invites, target) {
				return ErrLobby
			}
			r.Invites = nil
		} else {
			r.Invites = []string{target}
		}
		return nil
	}
	if r.Kind == League {
		return ErrLobby
	}
	if action == "chooseTeam" {
		if team < 1 || team > 2 || target != "" {
			return ErrLobby
		}
		if r.Teams[user] == team {
			return nil
		}
		if r.count(team) >= 2 {
			return ErrLobby
		}
		r.Teams[user] = team
		r.clearConsent(user)
		return nil
	}
	if team != 0 || !slices.Contains(r.UserIDs, target) || r.Teams[user] == r.Teams[target] {
		return ErrLobby
	}
	switch action {
	case "requestSwap":
		if r.Swaps == nil {
			r.Swaps = map[string]string{}
		}
		r.Swaps[user] = target
	case "acceptSwap", "declineSwap":
		if r.Swaps[target] != user {
			return ErrLobby
		}
		delete(r.Swaps, target)
		if action == "acceptSwap" {
			r.Teams[user], r.Teams[target] = r.Teams[target], r.Teams[user]
			r.clearConsent(user)
			r.clearConsent(target)
		}
	default:
		return ErrLobby
	}
	return nil
}

// Freeze the two team slots independently of room display order.
func (r Room) Roster() ([]string, error) {
	if r.Mode != Duo {
		return slices.Clone(r.UserIDs), nil
	}
	if len(r.UserIDs) != 4 || len(r.Teams) != 4 || r.count(1) != 2 || r.count(2) != 2 {
		return nil, ErrLobby
	}
	var out []string
	for _, team := range []int32{1, 2} {
		for _, u := range r.UserIDs {
			if r.Teams[u] == team {
				out = append(out, u)
			}
		}
	}
	return out, nil
}
