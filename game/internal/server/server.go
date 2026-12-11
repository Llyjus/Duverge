package server

import (
	"context"
	"log/slog"

	"game/internal/config"
	transportgrpc "game/internal/transport/grpc"
)

type Server struct {
	grpc *transportgrpc.Server
}

func New(cfg config.Config, logger *slog.Logger) *Server {
	return &Server{grpc: transportgrpc.NewServer(cfg.Server.GRPC, logger)}
}

func (s *Server) Run(ctx context.Context) error {
	return s.grpc.Serve(ctx)
}
