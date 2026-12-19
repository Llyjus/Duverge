package entity

import (
	"errors"
	"slices"
)

const (
	Custom = "custom"
	Match  = "match"
	Ranked = "ranked"
	League = "league"
	Solo   = "solo"
	Duo    = "duo"
)

var ErrLobby = errors.New("invalid room configuration or lobby action")

var ErrLeagueEligibility = errors.New("league eligibility required")

// Check the gateway's verified accounts against the roster read under WATCH.
func CheckLeagueEligibility(kind string, eligible []string, users ...string) error {
	if kind == League {
		for _, user := range users {
			if user == "" || !slices.Contains(eligible, user) {
				return ErrLeagueEligibility
			}
		}
	}
	return nil
}

type Options struct {
	Kind string
	Mode string
	Team int32
}

func (r *Room) Defaults() {
	if r.Kind == "" {
		r.Kind = Custom
	}
	if r.Mode == "" {
		r.Mode = Solo
	}
}

func capacity(kind, mode string) int64 {
	switch kind {
	case Custom:
		return 4
	case Match:
		return 3
	case Ranked:
		return 2
	case League:
		if mode == Solo {
			return 1
		}
		return 2
	}
	return 0
}

func (r *Room) Configure(o Options) error {
	if o.Kind == "" {
		o.Kind = Custom
	}
	if o.Mode == "" {
		o.Mode = Solo
	}
	limit := capacity(o.Kind, o.Mode)
	if limit == 0 || o.Mode != Solo && o.Mode != Duo || int64(len(r.UserIDs)) > limit || o.Team < 0 || o.Team > 2 || o.Mode == Solo && o.Team != 0 {
		return ErrLobby
	}
	r.Kind, r.Mode, r.MaximumSize = o.Kind, o.Mode, limit
	r.Swaps = nil
	r.Invites = nil
	r.Prepared = nil
	r.Teams = nil
	if o.Mode == Duo {
		r.Teams = map[string]int32{}
		for j, u := range r.UserIDs {
			team := int32(j%2 + 1)
			if o.Kind == League {
				team = 1
			}
			if j == 0 && o.Team != 0 {
				team = o.Team
			}
			r.Teams[u] = team
		}
	}
	return nil
}

func (r *Room) Action(user, action, mode, target string, team int32) error {
	if action == "cancelSearch" && r.Status == Searching && r.HosterID == user && user != "" {
		r.Status = RoomStatusWaiting
		r.Prepared = nil
		return nil
	}
	if r.Status != RoomStatusWaiting || user == "" || !slices.Contains(r.UserIDs, user) {
		return ErrLobby
	}
	r.Defaults()
	if action == "setMode" && user == r.HosterID && target == "" && team == 0 && (mode == Solo || mode == Duo) {
		if r.Mode == mode {
			return nil
		}
		return r.Configure(Options{Kind: r.Kind, Mode: mode})
	}
	if mode != "" {
		return ErrLobby
	}
	return r.teamAction(user, action, target, team)
}
