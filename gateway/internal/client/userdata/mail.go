package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	gen "gateway/proto/userdata/gen"
)

func (c *Client) ListMail(ctx context.Context, req *gen.MailPage) ([]*gen.Letter, error) {
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.Inbox, error) {
		return gen.NewMailServiceClient(c.conn).ListMail(ctx, req)
	})
	if err != nil {
		return nil, err
	}
	if res.GetPlayerId() != req.PlayerId || len(res.Letters) > int(req.Limit) {
		return nil, fmt.Errorf("invalid inbox")
	}
	for _, v := range res.Letters {
		if v.GetMailId() == "" || v.Gold < 0 || v.Ore < 0 {
			return nil, fmt.Errorf("invalid letter")
		}
	}
	return res.Letters, nil
}

func (c *Client) ReadMail(ctx context.Context, req *gen.MailSelection) (int32, error) {
	res, err := gen.NewMailServiceClient(c.conn).ReadMail(ctx, req)
	if err != nil {
		return 0, err
	}
	if res.GetPlayerId() != req.PlayerId || res.Changed < 0 {
		return 0, fmt.Errorf("invalid mail response")
	}
	return res.Changed, nil
}

func (c *Client) DeleteRead(ctx context.Context, req *gen.MailSelection) (int32, error) {
	res, err := gen.NewMailServiceClient(c.conn).DeleteRead(ctx, req)
	if err != nil {
		return 0, err
	}
	if res.GetPlayerId() != req.PlayerId || res.Changed < 0 {
		return 0, fmt.Errorf("invalid mail response")
	}
	return res.Changed, nil
}

func (c *Client) ClaimMail(ctx context.Context, req *gen.MailSelection) (*gen.MailReward, error) {
	res, err := gen.NewMailServiceClient(c.conn).ClaimMail(ctx, req)
	if err != nil {
		return nil, err
	}
	if res.GetPlayerId() != req.PlayerId || res.Gold < 0 || res.Ore < 0 || res.BalanceGold < res.Gold || res.BalanceOre < res.Ore {
		return nil, fmt.Errorf("invalid claim response")
	}
	return res, nil
}
