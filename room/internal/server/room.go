package server

import (
	"log/slog"

	"room/internal/service"
	"room/proto/gen"

	"github.com/redis/go-redis/v9"
)

type RoomServer struct {
	gen.UnimplementedRoomServiceServer
	client             *redis.Client
	idempotencyService *service.IdempotencyService
	logger             *slog.Logger
}

func NewRoomServer(client *redis.Client, loggers ...*slog.Logger) *RoomServer {
	logger := slog.Default()
	if len(loggers) > 0 && loggers[0] != nil {
		logger = loggers[0]
	}
	return &RoomServer{
		client:             client,
		idempotencyService: service.NewIdempotencyService(client),
		logger:             logger,
	}
}
