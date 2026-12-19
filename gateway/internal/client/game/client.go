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

	"gateway/internal/client/transport"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const protocolVersion = 1

type RoomEndGame interface {
	EndGame(context.Context, *roomv1.EndGameRequest) (*roomv1.EndGameResponse, error)
}

type Client struct {
	conn              *grpc.ClientConn
	gatewayID         string
	rooms             RoomEndGame
	logger            *slog.Logger
	closeOnce         sync.Once
	commands          chan command
	RecordMatchResult func(context.Context, *gamev1.GameCompleted) error
	OnBroadcast       func(*gamev1.Broadcast) // Set before Run. Must not block.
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
	conn, err := transport.Dial(address, "game")
	if err != nil {
		return nil, fmt.Errorf("create Game gRPC client: %w", err)
	}
	return &Client{commands: make(chan command), conn: conn, gatewayID: gatewayID, rooms: rooms, logger: logger}, nil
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
			case <-streamCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	// Only this loop writes to the stream, including heartbeats and completion ACKs.
	pending := map[string]command{}
	defer func() {
		for _, q := range pending {
			close(q.reply)
		}
	}()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case q := <-c.commands:
			if q.ctx.Err() != nil {
				continue
			}
			pending[q.msg.RequestId] = q
			if err := stream.Send(q.msg); err != nil {
				return err
			}
		case <-ticker.C:
			for key, q := range pending {
				if q.ctx.Err() != nil {
					delete(pending, key)
				}
			}
			if err := stream.Send(c.heartbeat()); err != nil {
				return err
			}
		case item := <-received:
			if item.err != nil {
				return item.err
			}
			if b := item.message.GetBroadcast(); b != nil {
				if c.OnBroadcast != nil {
					c.OnBroadcast(b)
				}
				continue
			}
			key := item.message.GetRequestId()
			if q, ok := pending[key]; ok && matches(q.msg, item.message) {
				delete(pending, key)
				if q.ctx.Err() == nil && q.deliver != nil {
					q.deliver(item.message)
				}
				q.reply <- item.message
				continue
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
	// Persist first. A room cleanup retry can replay the same immutable completion.
	if len(completed.GetSettlement()) > 0 {
		var saveErr error
		if c.RecordMatchResult == nil {
			saveErr = status.Error(codes.Unavailable, "result recorder unavailable")
		} else {
			saveErr = c.RecordMatchResult(rpcCtx, completed)
		}
		if saveErr != nil {
			ack.Retryable = true
			ack.ErrorCode = errorCode(saveErr)
			ack.ErrorMessage = "match result not recorded"
			if sendErr := stream.Send(c.acknowledgement(ack)); sendErr != nil {
				return errors.Join(saveErr, sendErr)
			}
			return saveErr
		}
	}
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

type command struct {
	ctx     context.Context
	msg     *gamev1.GatewayMessage
	reply   chan *gamev1.GameMessage
	deliver func(*gamev1.GameMessage)
}

func (c *Client) control(ctx context.Context, control *gamev1.GameControl) (*gamev1.InstanceStatus, error) {
	msg := c.baseMessage()
	msg.RequestId = uuid.NewString()
	msg.Body = &gamev1.GatewayMessage_GameControl{GameControl: control}
	result, err := c.exchange(ctx, msg, nil)
	return result.GetInstanceStatus(), err
}

func (c *Client) exchange(ctx context.Context, msg *gamev1.GatewayMessage, deliver func(*gamev1.GameMessage)) (*gamev1.GameMessage, error) {
	q := command{ctx, msg, make(chan *gamev1.GameMessage, 1), deliver}
	select {
	case c.commands <- q:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case result := <-q.reply:
		if result == nil {
			return nil, errors.New("game stream disconnected")
		}
		return result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// StartInstance supports legacy starts without a fixed roster.
func (c *Client) StartInstance(parent context.Context, room, id string) error {
	return c.StartRoomInstance(parent, room, &roomv1.StartGameResponse{GameInstanceId: id})
}

// StartRoomInstance compensates an already committed Room.StartGame. A lost reply
// can mean Game created the instance, so send an ordered STOP in that case.
func (c *Client) StartRoomInstance(parent context.Context, room string, start *roomv1.StartGameResponse) error {
	id := start.GetGameInstanceId()
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	res, err := c.control(ctx, &gamev1.GameControl{InstanceId: id, RoomId: room, Action: gamev1.ControlAction_CONTROL_ACTION_START, RoomType: start.GetRoomType(), GameMode: start.GetGameMode(), UserIds: start.GetUserIds()})
	if err == nil && res.State == gamev1.InstanceState_INSTANCE_STATE_RUNNING {
		return nil
	}
	if err == nil {
		err = fmt.Errorf("game refused start: %s", res.Detail)
	}
	slog.Warn("game start failed", "instance", id, "error", err)
	cleanup, stop := context.WithTimeout(context.WithoutCancel(parent), 4*time.Second)
	defer stop()
	if res == nil {
		short, done := context.WithTimeout(cleanup, time.Second)
		stopped, e := c.control(short, &gamev1.GameControl{InstanceId: id, RoomId: room, Action: gamev1.ControlAction_CONTROL_ACTION_STOP})
		done()
		if e != nil || stopped.GetState() != gamev1.InstanceState_INSTANCE_STATE_STOPPED {
			slog.Error("game cleanup unconfirmed", "instance", id, "error", e)
		}
	}
	req := &roomv1.EndGameRequest{RoomId: room, GameInstanceId: id, MessageId: "start-rollback:" + id}
	for n := 0; n < 3; n++ {
		reply, e := c.rooms.EndGame(cleanup, req)
		if e == nil && reply != nil {
			return err
		} // false means this instance no longer owns the room.
		slog.Error("room rollback failed", "instance", id, "error", e)
		select {
		case <-cleanup.Done():
			return errors.Join(err, cleanup.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("room rollback unconfirmed: %w", err)
}

func matches(q *gamev1.GatewayMessage, r *gamev1.GameMessage) bool {
	if v := q.GetGameControl(); v != nil {
		return r.GetInstanceStatus() != nil && v.InstanceId == r.GetInstanceStatus().InstanceId
	}
	if v := q.GetPlayerReconnect(); v != nil {
		a := r.GetJoinResponse()
		return a != nil && a.InstanceId == v.InstanceId && a.UserId == v.UserId
	}
	if v := q.GetPlayerJoin(); v != nil {
		a := r.GetJoinResponse()
		return a != nil && a.InstanceId == v.InstanceId && a.UserId == v.UserId
	}
	a, v := r.GetActionResponse(), q.GetPlayerAction()
	return v != nil && a != nil && a.InstanceId == v.InstanceId && a.UserId == v.UserId && a.Sequence == v.Sequence
}

// Player sends through the same writer as START and ACK. The callback queues
// the response before the stream loop can deliver the subsequent broadcast.
func (c *Client) Player(ctx context.Context, join *gamev1.PlayerJoin, action *gamev1.PlayerAction, deliver func(*gamev1.GameMessage)) error {
	msg := c.baseMessage()
	msg.RequestId = uuid.NewString()
	if join != nil {
		msg.Body = &gamev1.GatewayMessage_PlayerJoin{PlayerJoin: join}
	} else {
		msg.Body = &gamev1.GatewayMessage_PlayerAction{PlayerAction: action}
	}
	_, err := c.exchange(ctx, msg, deliver)
	return err
}

func (c *Client) Reconnect(ctx context.Context, user, id string, deliver func(*gamev1.GameMessage)) error {
	msg := c.baseMessage()
	msg.RequestId = uuid.NewString()
	msg.Body = &gamev1.GatewayMessage_PlayerReconnect{PlayerReconnect: &gamev1.PlayerReconnect{UserId: user, InstanceId: id}}
	_, err := c.exchange(ctx, msg, deliver)
	return err
}
