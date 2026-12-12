package game

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	gamev1 "gateway/proto/game/gen"
	roomv1 "gateway/proto/room/gen"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const protocolVersion = 1

type RoomEndGame interface {
	EndGame(context.Context, *roomv1.EndGameRequest) (*roomv1.EndGameResponse, error)
}

type Client struct {
	conn      *grpc.ClientConn
	gatewayID string
	rooms     RoomEndGame
	logger    *slog.Logger
	closeOnce sync.Once
}

func NewClient(address, gatewayID string, rooms RoomEndGame, logger *slog.Logger) (*Client, error) {
	if address == "" || rooms == nil {
		return nil, errors.New("Game address and Room EndGame client are required")
	}
	if gatewayID == "" {
		if host, err := os.Hostname(); err == nil && host != "" {
			gatewayID = host
		} else {
			gatewayID = uuid.NewString()
		}
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create Game gRPC client: %w", err)
	}
	return &Client{conn: conn, gatewayID: gatewayID, rooms: rooms, logger: logger}, nil
}

// Run maintains one long-lived Gateway-to-Game stream. It reconnects after
// transport failures and returns only after ctx is canceled.
func (c *Client) Run(ctx context.Context) error {
	backoff := time.Second
	for ctx.Err() == nil {
		err := c.runStream(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if c.logger != nil {
			c.logger.WarnContext(ctx, "Game stream disconnected; reconnecting", "error", err, "backoff", backoff)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
	return nil
}

func (c *Client) runStream(ctx context.Context) error {
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	stream, err := gamev1.NewGameServiceClient(c.conn).Connect(streamCtx)
	if err != nil {
		return err
	}
	if err := stream.Send(c.heartbeat()); err != nil {
		return err
	}
	type receive struct {
		message *gamev1.GameMessage
		err     error
	}
	received := make(chan receive, 1)
	go func() {
		for {
			msg, err := stream.Recv()
			select {
			case received <- receive{msg, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := stream.Send(c.heartbeat()); err != nil {
				return err
			}
		case item := <-received:
			if item.err != nil {
				return item.err
			}
			if completed := item.message.GetGameCompleted(); completed != nil {
				if err := c.handleCompletion(ctx, stream, completed); err != nil && c.logger != nil {
					c.logger.WarnContext(ctx, "failed to handle Game completion", "completion_id", completed.GetCompletionId(), "error", err)
				}
			}
		}
	}
}

func (c *Client) handleCompletion(ctx context.Context, stream gamev1.GameService_ConnectClient, completed *gamev1.GameCompleted) error {
	ack := &gamev1.GameCompletionAck{CompletionId: completed.GetCompletionId()}
	if completed.GetCompletionId() == "" || completed.GetInstanceId() == "" || completed.GetRoomId() == "" {
		ack.ErrorCode = gamev1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
		ack.ErrorMessage = "completion_id, instance_id, and room_id are required"
		if err := stream.Send(c.acknowledgement(ack)); err != nil {
			return err
		}
		return errors.New(ack.GetErrorMessage())
	}
	request := &roomv1.EndGameRequest{
		RoomId: completed.GetRoomId(), MessageId: completed.GetCompletionId(),
		GameInstanceId: completed.GetInstanceId(), CompletedAtUnixMillis: completed.GetCompletedAtUnixMillis(),
	}
	rpcCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	response, err := c.rooms.EndGame(rpcCtx, request)
	if err != nil {
		ack.Retryable = status.Code(err) == codes.Unavailable
		ack.ErrorCode = errorCode(err)
		ack.ErrorMessage = err.Error()
		if sendErr := stream.Send(c.acknowledgement(ack)); sendErr != nil {
			return errors.Join(err, sendErr)
		}
		return err
	}
	ack.Handled = true
	ack.RoomUpdated = response.GetResult()
	if err := stream.Send(c.acknowledgement(ack)); err != nil {
		return err
	}
	return nil
}

func (c *Client) baseMessage() *gamev1.GatewayMessage {
	return &gamev1.GatewayMessage{MessageId: uuid.NewString(), GatewayId: c.gatewayID, ProtocolVersion: protocolVersion, SentAt: timestamppb.Now()}
}

func (c *Client) heartbeat() *gamev1.GatewayMessage {
	message := c.baseMessage()
	message.Body = &gamev1.GatewayMessage_Heartbeat{Heartbeat: &gamev1.Heartbeat{Nonce: uuid.NewString(), LeaseSeconds: 30}}
	return message
}

func (c *Client) acknowledgement(ack *gamev1.GameCompletionAck) *gamev1.GatewayMessage {
	message := c.baseMessage()
	message.MessageId = ack.GetCompletionId()
	message.RequestId = ack.GetCompletionId()
	message.Body = &gamev1.GatewayMessage_GameCompletionAck{GameCompletionAck: ack}
	return message
}

func errorCode(err error) gamev1.ErrorCode {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return gamev1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT
	case codes.NotFound:
		return gamev1.ErrorCode_ERROR_CODE_NOT_FOUND
	case codes.PermissionDenied:
		return gamev1.ErrorCode_ERROR_CODE_PERMISSION_DENIED
	case codes.FailedPrecondition:
		return gamev1.ErrorCode_ERROR_CODE_FAILED_PRECONDITION
	case codes.ResourceExhausted:
		return gamev1.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED
	case codes.Unavailable, codes.DeadlineExceeded:
		return gamev1.ErrorCode_ERROR_CODE_UNAVAILABLE
	default:
		return gamev1.ErrorCode_ERROR_CODE_INTERNAL
	}
}

func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() { err = c.conn.Close() })
	return err
}
