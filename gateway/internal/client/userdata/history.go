package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	"gateway/internal/errors"
	gen "gateway/proto/userdata/gen"
)

func (c *Client) RecentMatches(ctx context.Context, id string, offset, limit int32) ([]*gen.RecentMatch, error) {
	req := &gen.RecentMatchesRequest{PlayerId: id, Offset: offset, Limit: limit}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.RecentMatchesResponse, error) { return c.client.RecentMatches(ctx, req) })
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if res.GetPlayerId() != id || len(res.Matches) > int(limit) {
		return nil, fmt.Errorf("invalid history response")
	}
	for _, m := range res.Matches {
		found := false
		for _, p := range m.Players {
			if !playerIDPattern.MatchString(p.GetPlayerId()) {
				return nil, fmt.Errorf("invalid participant ID")
			}
			if p.PlayerId == id && p.TeamId == m.TeamId && p.Rank == m.Rank {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("unexpected player history")
		}
	}
	return res.Matches, nil
}
