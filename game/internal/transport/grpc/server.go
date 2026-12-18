package grpc

import (
	"context"
	"errors"
	"fmt"
	"game/internal/instance"
	"log/slog"
	"net"
	"strconv"
	"time"

	"game/internal/config"
	gamev1 "game/proto/gateway/gen"
	grpcserver "google.golang.org/grpc"
)

const gracefulShutdownTimeout = 10 * time.Second

type Server struct {
	server  *grpcserver.Server
	address string
	logger  *slog.Logger
}

func NewServer(cfg config.GRPCConfig, logger *slog.Logger, completions *CompletionStreams, managers ...*instance.Manager) *Server {
	server := grpcserver.NewServer()
	gamev1.RegisterGameServiceServer(server, NewGameHandler(logger, completions, managers...))
	return &Server{
		server:  server,
		address: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		logger:  logger,
	}
}

// Serve listens until the context is canceled or the gRPC server exits.
func (s *Server) Serve(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.address, err)
	}
	defer listener.Close()
	if s.logger != nil {
		s.logger.Info("gRPC server listening", "address", s.address)
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- s.server.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, grpcserver.ErrServerStopped) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("serve gRPC on %s: %w", s.address, err)
		}
		return nil
	case <-ctx.Done():
		shutdownDone := make(chan struct{})
		go func() {
			s.server.GracefulStop()
			close(shutdownDone)
		}()
		select {
		case <-shutdownDone:
		case <-time.After(gracefulShutdownTimeout):
			if s.logger != nil {
				s.logger.Warn("gRPC graceful shutdown timed out; forcing stop")
			}
			s.server.Stop()
			<-shutdownDone
		}
		if err := <-serveErr; err != nil && !errors.Is(err, grpcserver.ErrServerStopped) {
			return fmt.Errorf("serve gRPC on %s: %w", s.address, err)
		}
		return nil
	}
}
