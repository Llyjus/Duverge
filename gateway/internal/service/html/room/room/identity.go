package room

import (
	"context"
	serverresponse "gateway/internal/service/html/serverResponse"
)

type PlayerIdentities interface {
	ResolvePlayerID(context.Context, string) (string, error)
	ResolveAccountID(context.Context, string) (string, error)
}

func (h *Handler) WithPlayerIDs(ids PlayerIdentities) *Handler {
	h.identities = ids
	return h
}

// Translate every identity field together. Do not mix public IDs and accounts in a snapshot.
func (h *Handler) publicSnapshot(ctx context.Context, s *serverresponse.GetRoomInfoResponse) error {
	ids := map[string]string{"": ""}
	var failure error
	public := func(account string) string {
		if v, ok := ids[account]; ok {
			return v
		}
		if failure != nil {
			return ""
		}
		id, err := h.identities.ResolvePlayerID(ctx, account)
		if err != nil {
			failure = err
			return ""
		}
		ids[account] = id
		return id
	}
	convert := func(accounts []string) []string {
		result := make([]string, len(accounts))
		for i, a := range accounts {
			result[i] = public(a)
		}
		return result
	}
	s.Users = convert(s.Users)
	s.RoomID = s.Users
	s.HostID = public(s.HostID)
	s.Prepared = convert(s.Prepared)
	s.Invites = convert(s.Invites)
	teams := make(map[string]int32, len(s.Teams))
	for a, t := range s.Teams {
		teams[public(a)] = t
	}
	s.Teams = teams
	swaps := make(map[string]string, len(s.Swaps))
	for a, b := range s.Swaps {
		swaps[public(a)] = public(b)
	}
	s.Swaps = swaps
	return failure
}
