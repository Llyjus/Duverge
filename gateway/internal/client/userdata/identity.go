package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	"gateway/internal/errors"
	gen "gateway/proto/userdata/gen"
	"regexp"
)

var playerIDPattern = regexp.MustCompile(`^[1-9][0-9]{11}$`)

// ResolvePlayerID is internal. HTTP responses should only expose the public ID.
func (c *Client) ResolvePlayerID(ctx context.Context, account string) (string, error) {
	req := &gen.PlayerIdRequest{Lookup: &gen.PlayerIdRequest_AccountId{AccountId: account}}
	res, err := c.lookup(ctx, req)
	if err != nil {
		return "", err
	}
	return res.GetPlayerId(), nil
}

func (c *Client) ResolveAccountID(ctx context.Context, player string) (string, error) {
	req := &gen.PlayerIdRequest{Lookup: &gen.PlayerIdRequest_PlayerId{PlayerId: player}}
	res, err := c.lookup(ctx, req)
	if err != nil {
		return "", err
	}
	return res.GetAccountId(), nil
}

func (c *Client) lookup(ctx context.Context, req *gen.PlayerIdRequest) (*gen.PlayerIdResponse, error) {
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.PlayerIdResponse, error) {
		return c.client.ResolvePlayerId(ctx, req)
	})
	if err != nil {
		return nil, errors.MapDependencyError(err)
	}
	if res.GetAccountId() == "" || !playerIDPattern.MatchString(res.GetPlayerId()) ||
		(req.GetAccountId() != "" && req.GetAccountId() != res.GetAccountId()) ||
		(req.GetPlayerId() != "" && req.GetPlayerId() != res.GetPlayerId()) {
		return nil, fmt.Errorf("UserData player identity response does not match request")
	}
	return res, nil
}
