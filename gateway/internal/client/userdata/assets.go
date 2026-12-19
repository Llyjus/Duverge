package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	"gateway/internal/errors"
	gen "gateway/proto/userdata/gen"
)

func (c *Client) GetBalance(ctx context.Context, id string) (*gen.BalanceResponse, error) {
	req := &gen.BalanceRequest{PlayerId: id}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.BalanceResponse, error) {
		return gen.NewAssetServiceClient(c.conn).GetBalance(ctx, req)
	})
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if res.GetPlayerId() != id || res.Gold < 0 || res.Ore < 0 {
		return nil, fmt.Errorf("invalid wallet response")
	}
	return res, nil
}
