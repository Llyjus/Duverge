package grpc

import (
	"context"
	"errors"
	"game/internal/instance"
	"hash/maphash"
	"io"
	"log/slog"
	"sync"

	gamev1 "game/proto/gateway/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type GameHandler struct {
	gamev1.UnimplementedGameServiceServer
	instances   *instance.Manager
	logger      *slog.Logger
	completions *CompletionStreams
}

func NewGameHandler(logger *slog.Logger, completions *CompletionStreams, managers ...*instance.Manager) *GameHandler {
	if completions == nil {
		completions = NewCompletionStreams()
	}
	var manager *instance.Manager
	if len(managers) > 0 {
		manager = managers[0]
	} else {
		manager = instance.NewManager()
	}
	return &GameHandler{instances: manager, logger: logger, completions: completions}
}

func (h *GameHandler) Connect(stream gamev1.GameService_ConnectServer) (result error) {
	var session *GatewayStream
	defer func() { h.completions.Unregister(session) }()
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	type packet struct {
		msg *gamev1.GatewayMessage
		err error
	}
	incoming := make(chan packet, 1)
	go func() {
		for {
			msg, err := stream.Recv()
			select {
			case incoming <- packet{msg, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	// One reader and bounded FIFO workers. Commands for a match always use
	// the same lane, including START, STOP and reconnect. Send is serialized
	// by GatewayStream, while heartbeats and completion ACKs bypass the queues.
	var lanes [8]chan *gamev1.GatewayMessage
	seed := maphash.MakeSeed()
	failed := make(chan error, 1)
	var workers sync.WaitGroup
	defer func() {
		for _, q := range lanes {
			if q != nil {
				close(q)
			}
		}
		workers.Wait()
		// Recv can reach EOF before the last queued response fails to send.
		if result == nil {
			select {
			case result = <-failed:
			default:
			}
		}
	}()
	for {
		var item packet
		select {
		case err := <-failed:
			return err
		case item = <-incoming:
		case <-ctx.Done():
			return nil
		}
		message, err := item.msg, item.err
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, stream.Context().Err()) || status.Code(err) == codes.Canceled {
				return nil
			}
			if h.logger != nil {
				h.logger.WarnContext(stream.Context(), "gateway stream receive failed", "error", err)
			}
			return err
		}
		if message.GetGatewayId() == "" {
			return status.Error(codes.InvalidArgument, "gateway_id is required on stream messages")
		}
		if session == nil {
			session, err = h.completions.Register(message.GetGatewayId(), func(outbound *gamev1.GameMessage) error {
				return stream.Send(outbound)
			})
			if err != nil {
				return status.Error(codes.InvalidArgument, err.Error())
			}
		}
		if session.gatewayID != message.GetGatewayId() {
			return status.Error(codes.InvalidArgument, "gateway_id changed within Connect stream")
		}
		if id, ok := matchID(message); ok {
			index := maphash.String(seed, id) % uint64(len(lanes))
			q := lanes[index]
			if q == nil {
				q = make(chan *gamev1.GatewayMessage, 16)
				lanes[index] = q
				workers.Go(func() {
					for m := range q {
						if ctx.Err() != nil {
							return
						}
						if err := h.handleMatch(session, m); err != nil {
							select {
							case failed <- err:
							default:
							}
							return
						}
					}
				})
			}
			select {
			case q <- message:
			case err := <-failed:
				return err
			case <-ctx.Done():
				return nil
			}
			continue
		}
		if heartbeat := message.GetHeartbeat(); heartbeat != nil {
			if err := session.Send(&gamev1.GameMessage{
				ProtocolVersion: message.GetProtocolVersion(),
				SentAt:          timestamppb.Now(),
				Body: &gamev1.GameMessage_HeartbeatResponse{HeartbeatResponse: &gamev1.HeartbeatResponse{
					Nonce: heartbeat.GetNonce(), LeaseSeconds: heartbeat.GetLeaseSeconds(),
				}},
			}); err != nil {
				return err
			}
		}
		if ack := message.GetGameCompletionAck(); ack != nil && !h.completions.Acknowledge(session, ack) && h.logger != nil {
			h.logger.WarnContext(stream.Context(), "received unmatched game completion acknowledgement",
				"gateway_id", session.gatewayID, "completion_id", ack.GetCompletionId())
		}
		if h.logger != nil {
			h.logger.DebugContext(stream.Context(), "received gateway message",
				"message_id", message.GetMessageId(),
				"request_id", message.GetRequestId(),
				"gateway_id", message.GetGatewayId(),
			)
		}
	}
}

func (h *GameHandler) control(c *gamev1.GameControl) *gamev1.InstanceStatus {
	r := &gamev1.InstanceStatus{InstanceId: c.InstanceId, State: instance.StateFailed}
	if c.RoomId == "" || c.InstanceId == "" {
		r.Detail = "missing room or instance"
		return r
	}
	switch c.Action {
	case gamev1.ControlAction_CONTROL_ACTION_START:
		i, err := h.instances.CreateRoomMatch(c.InstanceId, c.RoomId, c.RoomType, c.GetGameMode(), c.GetUserIds())
		if errors.Is(err, instance.ErrInstanceExists) {
			i, err = h.instances.GetInstance(c.InstanceId)
		}
		if err != nil {
			r.Detail = err.Error()
			return r
		}
		if i.RoomID() != c.RoomId || i.GetState() != instance.StateRunning || i.RoomType() != c.RoomType || !i.MatchesLineup(c.GetGameMode(), c.GetUserIds()) {
			r.Detail = "instance conflict"
			return r
		}
		r.State = instance.StateRunning
	case gamev1.ControlAction_CONTROL_ACTION_STOP:
		i, err := h.instances.GetInstance(c.InstanceId)
		if err == nil {
			if i.RoomID() != c.RoomId {
				r.Detail = "instance conflict"
				return r
			}
			err = h.instances.RemoveInstance(c.InstanceId)
		}
		if err != nil && !errors.Is(err, instance.ErrInstanceNotFound) {
			r.Detail = err.Error()
			return r
		}
		r.State = instance.StateStopped
	default:
		r.Detail = "unsupported control"
	}
	return r
}

func matchID(m *gamev1.GatewayMessage) (string, bool) {
	switch {
	case m.GetGameControl() != nil:
		return m.GetGameControl().InstanceId, true
	case m.GetPlayerJoin() != nil:
		return m.GetPlayerJoin().InstanceId, true
	case m.GetPlayerReconnect() != nil:
		return m.GetPlayerReconnect().InstanceId, true
	case m.GetPlayerAction() != nil:
		return m.GetPlayerAction().InstanceId, true
	}
	return "", false
}

func (h *GameHandler) handleMatch(session *GatewayStream, m *gamev1.GatewayMessage) error {
	if control := m.GetGameControl(); control != nil {
		result := h.control(control)
		return session.Send(&gamev1.GameMessage{RequestId: m.RequestId, ProtocolVersion: m.ProtocolVersion, SentAt: timestamppb.Now(), Body: &gamev1.GameMessage_InstanceStatus{InstanceStatus: result}})
	}
	return h.player(session, m)
}
