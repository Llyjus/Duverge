package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"game/internal/config"
	"game/internal/instance"
	transportgrpc "game/internal/transport/grpc"
)

type Server struct {
	grpc      *transportgrpc.Server
	instances *instance.Manager
	logger    *slog.Logger
	config    config.Config
}

func New(cfg config.Config, logger *slog.Logger) *Server {
	return &Server{
		grpc:      transportgrpc.NewServer(cfg.Server.GRPC, logger),
		instances: instance.NewManager(),
		logger:    logger,
		config:    cfg,
	}
}

func (s *Server) Run(ctx context.Context) (runErr error) {
	runErr = s.grpc.Serve(ctx)
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.instances.StopAll(stopCtx); err != nil {
		runErr = errors.Join(runErr, err)
		if s.logger != nil {
			s.logger.Error("failed to stop game instances", "error", err)
		}
	}
	return runErr
}

func (s *Server) InstanceManager() *instance.Manager { return s.instances }
