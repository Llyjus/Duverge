package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	"gateway/internal/errors"
	gen "gateway/proto/userdata/gen"
)

func (c *Client) ListFriends(ctx context.Context, id, kind string, offset, limit int32) ([]string, error) {
	req := &gen.FriendListRequest{PlayerId: id, Kind: kind, Offset: offset, Limit: limit}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.FriendListResponse, error) {
		return gen.NewFriendServiceClient(c.conn).ListFriends(ctx, req)
	})
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if len(res.GetPlayerIds()) > int(limit) {
		return nil, fmt.Errorf("invalid friend page size")
	}
	for _, other := range res.GetPlayerIds() {
		if !playerIDPattern.MatchString(other) || other == id {
			return nil, fmt.Errorf("invalid friend identity")
		}
	}
	return res.GetPlayerIds(), nil
}
func (c *Client) ChangeFriend(ctx context.Context, id, target, action string) error {
	req := &gen.FriendChangeRequest{PlayerId: id, TargetId: target, Action: action}
	res, err := gen.NewFriendServiceClient(c.conn).ChangeFriend(ctx, req)
	if err != nil {
		return errors.MapDependencyError(err)
	}
	if !res.GetSuccess() {
		return fmt.Errorf("friend action not acknowledged")
	}
	return nil
}
