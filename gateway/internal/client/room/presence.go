package room

import (
	"context"
	"gateway/internal/client/retry"
	"gateway/internal/function"
	pb "gateway/proto/room/gen"
	"github.com/redis/go-redis/v9"
)

// Presence reserves the disconnect message once across transient RPC retries.
type Presence struct {
	Rooms *Client
	Redis *redis.Client
}

func (p Presence) Connected(ctx context.Context, user, id string) (string, string, error) {
	reply, err := p.Rooms.client.UserConnected(ctx, &pb.UserConnectedRequest{UserId: user, ConnectionId: id})
	return reply.GetRoomId(), reply.GetGameInstanceId(), err
}

func (p Presence) NotifyUserDisconnected(ctx context.Context, user, id string) error {
	message, err := function.GenerateMessageID(ctx, p.Redis)
	if err != nil {
		return err
	}
	req := &pb.UserDisconnectedRequest{UserId: user, SessionId: id, MessageId: message}
	_, err = retry.Do(ctx, p.Rooms.retryPolicy, func(ctx context.Context) (*pb.UserDisconnectedResponse, error) {
		return p.Rooms.client.UserDisconnected(ctx, req)
	})
	return err
}
