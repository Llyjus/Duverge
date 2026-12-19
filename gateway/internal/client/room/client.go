package room

import (
	"context"
	"gateway/internal/client/retry"
	gen "gateway/proto/room/gen"

	"gateway/internal/client/transport"
	"google.golang.org/grpc"
)

type Client struct {
	client      gen.RoomServiceClient
	conn        *grpc.ClientConn
	retryPolicy retry.Policy
}

func (c *Client) GetClient() gen.RoomServiceClient {
	return c.client
}

func NewClient(addr string) (*Client, error) {
	return NewClientWithRetryPolicy(addr, retry.DefaultPolicy())
}

func NewClientWithRetryPolicy(addr string, policy retry.Policy) (*Client, error) {
	conn, err := transport.Dial(addr, "room")
	if err != nil {
		return nil, err
	}

	client := gen.NewRoomServiceClient(conn)

	return &Client{
		client:      client,
		conn:        conn,
		retryPolicy: policy,
	}, nil
}

// GetRoomInfo is safe to retry because it does not mutate Room state.
func (c *Client) GetRoomInfo(ctx context.Context, request *gen.GetRoomInfoRequest) (*gen.GetRoomInfoResponse, error) {
	return retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.GetRoomInfoResponse, error) {
		return c.client.GetRoomInfo(ctx, request)
	})
}

func (c *Client) CreateRoom(ctx context.Context, request *gen.CreateRoomRequest) (*gen.CreateRoomResponse, error) {
	return c.client.CreateRoom(ctx, request)
}

func (c *Client) JoinRoom(ctx context.Context, request *gen.JoinRoomRequest) (*gen.JoinRoomResponse, error) {
	return c.client.JoinRoom(ctx, request)
}

func (c *Client) LeaveRoom(ctx context.Context, request *gen.LeaveRoomRequest) (*gen.LeaveRoomResponse, error) {
	return c.client.LeaveRoom(ctx, request)
}

func (c *Client) SetPreparation(ctx context.Context, request *gen.SetPreparationRequest) (*gen.SetPreparationResponse, error) {
	return c.client.SetPreparation(ctx, request)
}

func (c *Client) StartGame(ctx context.Context, request *gen.StartGameRequest) (*gen.StartGameResponse, error) {
	return c.client.StartGame(ctx, request)
}

func (c *Client) EndGame(ctx context.Context, request *gen.EndGameRequest) (*gen.EndGameResponse, error) {
	return retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*gen.EndGameResponse, error) {
		return c.client.EndGame(ctx, request)
	})
}

func (c *Client) Close() {
	c.conn.Close()
}

func (c *Client) LobbyAction(ctx context.Context, request *gen.LobbyActionRequest) (*gen.LobbyActionResponse, error) {
	return c.client.LobbyAction(ctx, request)
}
