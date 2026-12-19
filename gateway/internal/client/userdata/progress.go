package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	"gateway/internal/errors"
	gen "gateway/proto/userdata/gen"
)

func (c *Client) GetPlayerProgress(ctx context.Context, id string) (*gen.PlayerProgressResponse, error) {
	req := &gen.PlayerProgressRequest{PlayerId: id}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.PlayerProgressResponse, error) {
		return c.client.GetPlayerProgress(ctx, req)
	})
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if res.GetPlayerId() != id || res.GetLevel() < 1 || res.GetExperience() < 0 {
		return nil, fmt.Errorf("invalid UserData player progress response")
	}
	return res, nil
}
