package userdata

import (
	"context"
	"fmt"
	"gateway/internal/client/retry"
	gen "gateway/proto/userdata/gen"
)

// PersistPrivate receives internal account names only from the authenticated TCP path.
func (c *Client) PersistPrivate(ctx context.Context, id, from, to, kind, content string, at int64) error {
	sender, err := c.ResolvePlayerID(ctx, from)
	if err != nil {
		return err
	}
	recipient, err := c.ResolvePlayerID(ctx, to)
	if err != nil {
		return err
	}
	req := &gen.PrivatePost{MessageId: id, SenderId: sender, RecipientId: recipient, Type: kind, Content: content, SentAtUnixMillis: at}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.PrivatePost, error) {
		return gen.NewPrivateChatServiceClient(c.conn).SavePrivate(ctx, req)
	})
	if err != nil {
		return err
	}
	if res.GetMessageId() != id || res.SenderId != sender || res.RecipientId != recipient || res.Cursor <= 0 {
		return fmt.Errorf("invalid private message receipt")
	}
	return nil
}

func (c *Client) PrivateHistory(ctx context.Context, req *gen.ChatPage) ([]*gen.PrivatePost, error) {
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.ChatHistory, error) {
		return gen.NewPrivateChatServiceClient(c.conn).History(ctx, req)
	})
	if err != nil {
		return nil, err
	}
	if len(res.Items) > int(req.Limit) {
		return nil, fmt.Errorf("invalid chat page")
	}
	after := req.After
	for _, v := range res.Items {
		if v.GetCursor() <= after || v.MessageId == "" || !playerIDPattern.MatchString(v.SenderId) || !playerIDPattern.MatchString(v.RecipientId) {
			return nil, fmt.Errorf("invalid private message")
		}
		from, to := v.SenderId, v.RecipientId
		if to == req.PlayerId {
			from, to = to, from
		}
		if from != req.PlayerId || (req.PeerId != "" && to != req.PeerId) {
			return nil, fmt.Errorf("unrelated conversation")
		}
		after = v.Cursor
	}
	return res.Items, nil
}

func (c *Client) ReadPrivate(ctx context.Context, req *gen.ChatRead) (int32, error) {
	res, err := gen.NewPrivateChatServiceClient(c.conn).MarkRead(ctx, req)
	if err != nil {
		return 0, err
	}
	return res.Changed, nil
}

func (c *Client) Conversations(ctx context.Context, req *gen.ConversationPage) (*gen.ConversationList, error) {
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.ConversationList, error) {
		return gen.NewPrivateChatServiceClient(c.conn).Conversations(ctx, req)
	})
	if err != nil {
		return nil, err
	}
	if res.TotalUnreadCount < 0 || len(res.Items) > int(req.Limit) {
		return nil, fmt.Errorf("invalid conversation page")
	}
	remaining := res.TotalUnreadCount
	seen := map[string]bool{}
	before := req.Before
	for _, row := range res.Items {
		if row.GetPeerId() == "" || row.UnreadCount < 0 || row.UnreadCount > remaining || seen[row.PeerId] || !validOlder(row.Latest, req.PlayerId, row.PeerId, before) {
			return nil, fmt.Errorf("invalid conversation summary")
		}
		remaining -= row.UnreadCount
		seen[row.PeerId] = true
		before = row.Latest.Cursor
	}
	return res, nil
}

func validOlder(v *gen.PrivatePost, player, peer string, before int64) bool {
	return v.GetCursor() > 0 && (before == 0 || v.Cursor < before) && v.MessageId != "" && player != peer && playerIDPattern.MatchString(peer) &&
		((v.SenderId == player && v.RecipientId == peer) || (v.SenderId == peer && v.RecipientId == player))
}

func (c *Client) OlderPrivate(ctx context.Context, req *gen.OlderPage) ([]*gen.PrivatePost, error) {
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.ChatHistory, error) {
		return gen.NewPrivateChatServiceClient(c.conn).Older(ctx, req)
	})
	if err != nil {
		return nil, err
	}
	if len(res.Items) > int(req.Limit) {
		return nil, fmt.Errorf("invalid history page")
	}
	before := req.Before
	for _, v := range res.Items {
		if !validOlder(v, req.PlayerId, req.PeerId, before) {
			return nil, fmt.Errorf("invalid private message")
		}
		before = v.Cursor
	}
	return res.Items, nil
}
