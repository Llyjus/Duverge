package grpc

import (
	"errors"
	"game/internal/instance"
	"io"
	"log/slog"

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

func (h *GameHandler) Connect(stream gamev1.GameService_ConnectServer) error {
	var session *GatewayStream
	defer func() { h.completions.Unregister(session) }()
	for {
		message, err := stream.Recv()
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
		if message.GetPlayerReconnect() != nil || message.GetPlayerJoin() != nil || message.GetPlayerAction() != nil {
			if err := h.player(session, message); err != nil {
				return err
			}
			continue
		}
		if control := message.GetGameControl(); control != nil {
			result := h.control(control)
			if err := session.Send(&gamev1.GameMessage{RequestId: message.RequestId, ProtocolVersion: message.ProtocolVersion, SentAt: timestamppb.Now(), Body: &gamev1.GameMessage_InstanceStatus{InstanceStatus: result}}); err != nil {
				return err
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
		i, err := h.instances.CreateInstanceForRoom(c.InstanceId, c.RoomId)
		if errors.Is(err, instance.ErrInstanceExists) {
			i, err = h.instances.GetInstance(c.InstanceId)
		}
		if err != nil {
			r.Detail = err.Error()
			return r
		}
		if i.RoomID() != c.RoomId || i.GetState() != instance.StateRunning {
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
