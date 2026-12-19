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

func (c *Client) ListInventory(ctx context.Context, id string, offset, limit int32) ([]*gen.InventoryItem, error) {
	req := &gen.InventoryRequest{PlayerId: id, Offset: offset, Limit: limit}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.InventoryResponse, error) {
		return gen.NewAssetServiceClient(c.conn).ListInventory(ctx, req)
	})
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if res.GetPlayerId() != id || len(res.Items) > int(limit) {
		return nil, fmt.Errorf("invalid inventory response")
	}
	for _, item := range res.Items {
		if item.GetQuantity() <= 0 || item.ItemId == "" || item.Name == "" || item.Rarity < 0 || item.Rarity > 3 {
			return nil, fmt.Errorf("invalid inventory item")
		}
	}
	return res.Items, nil
}

func (c *Client) ListCosmetics(ctx context.Context, id string) ([]*gen.Cosmetic, error) {
	req := &gen.CosmeticRequest{PlayerId: id}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.CosmeticResponse, error) {
		return gen.NewAssetServiceClient(c.conn).ListCosmetics(ctx, req)
	})
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if res.GetPlayerId() != id {
		return nil, fmt.Errorf("invalid cosmetic owner")
	}
	return res.Items, nil
}
