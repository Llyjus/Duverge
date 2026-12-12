package grpc

import (
	"errors"
	"io"
	"log/slog"

	gamev1 "game/proto/gateway/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type GameHandler struct {
	gamev1.UnimplementedGameServiceServer
	logger      *slog.Logger
	completions *CompletionStreams
}

func NewGameHandler(logger *slog.Logger, completions *CompletionStreams) *GameHandler {
	if completions == nil {
		completions = NewCompletionStreams()
	}
	return &GameHandler{logger: logger, completions: completions}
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
