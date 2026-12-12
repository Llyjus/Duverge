package grpc

import (
	"errors"
	"io"
	"log/slog"

	gamev1 "game/proto/gateway/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type GameHandler struct {
	gamev1.UnimplementedGameServiceServer
	logger *slog.Logger
}

func NewGameHandler(logger *slog.Logger) *GameHandler {
	return &GameHandler{logger: logger}
}

func (h *GameHandler) Connect(stream gamev1.GameService_ConnectServer) error {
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
		if h.logger != nil {
			h.logger.DebugContext(stream.Context(), "received gateway message",
				"message_id", message.GetMessageId(),
				"request_id", message.GetRequestId(),
			)
		}
	}
}
