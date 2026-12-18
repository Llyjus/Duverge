package server

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	"log/slog"
	"os"
	"time"

	"game/internal/config"
	"game/internal/instance"
	transportgrpc "game/internal/transport/grpc"
)

type Server struct {
	grpc               *transportgrpc.Server
	instances          *instance.Manager
	logger             *slog.Logger
	config             config.Config
	completionNotifier instance.CompletionNotifier
}

func New(cfg config.Config, logger *slog.Logger) *Server {
	return NewWithCompletionNotifier(cfg, logger, nil)
}

func NewWithCompletionNotifier(cfg config.Config, logger *slog.Logger, notifier instance.CompletionNotifier) *Server {
	streams := transportgrpc.NewCompletionStreams()
	if notifier == nil {
		notifier = streams
	}
	if cfg.MatchDuration <= 0 {
		cfg.MatchDuration = config.DefaultMatchDuration
	}
	if cfg.DrainTimeout <= 0 {
		cfg.DrainTimeout = cfg.MatchDuration + config.DrainAllowance
	}
	s := &Server{logger: logger, config: cfg, completionNotifier: notifier}
	s.instances = instance.NewTimedManager(cfg.MatchDuration, s.CompleteInstance)
	s.instances.Configure(cfg.Rules)
	s.grpc = transportgrpc.NewServer(cfg.Server.GRPC, logger, streams, s.instances)
	return s
}

func (s *Server) Run(ctx context.Context) (runErr error) {
	addr := os.Getenv("GAME_REDIS_ADDR")
	if addr == "" && s.config.StateMode == "checkpoint" {
		_ = s.instances.StopAll(ctx)
		return errors.New("checkpoint mode requires GAME_REDIS_ADDR")
	}
	if addr != "" {
		db := redis.NewClient(&redis.Options{Addr: addr})
		defer db.Close()
		recoverMatches := s.instances.RecoverMemory
		if s.config.StateMode == "checkpoint" {
			recoverMatches = s.instances.Recover
		}
		if err := recoverMatches(ctx, db); err != nil {
			_ = s.instances.StopAll(ctx)
			return err
		}
	}
	serveCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	served := make(chan error, 1)
	go func() { served <- s.grpc.Serve(serveCtx) }()
	waiting := true
	select {
	case runErr = <-served:
		waiting = false
	case <-s.instances.LeaseLost():
		stop()
		runErr = errors.New("game process lease lost")
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), s.config.DrainTimeout)
		slog.Info("draining game instances", "timeout", s.config.DrainTimeout)
		if err := s.instances.Drain(drain); err != nil {
			slog.Warn("game drain interrupted", "remaining", s.instances.GetInstanceCount(), "error", err)
		}
		cancel()
		stop()
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.instances.StopAll(stopCtx); err != nil {
		runErr = errors.Join(runErr, err)
		if s.logger != nil {
			s.logger.Error("failed to stop game instances", "error", err)
		}
	}
	if waiting {
		runErr = errors.Join(runErr, <-served)
	}
	return runErr
}

func (s *Server) InstanceManager() *instance.Manager { return s.instances }

// CompleteInstance is the explicit handoff used by game logic after it has
// determined, from authoritative state, that this instance is complete.
func (s *Server) CompleteInstance(ctx context.Context, instanceID string) error {
	gameInstance, err := s.instances.GetInstance(instanceID)
	if err != nil {
		return err
	}
	completion, started, err := gameInstance.Complete()
	if err != nil {
		return err
	}
	if started && s.logger != nil {
		s.logger.Info("game completion condition detected", "game_instance_id", completion.InstanceID, "room_id", completion.RoomID)
		s.logger.Info("game instance entered finishing state", "game_instance_id", completion.InstanceID, "room_id", completion.RoomID)
		s.logger.Info("game completion event generated", "game_instance_id", completion.InstanceID, "room_id", completion.RoomID, "completion_id", completion.CompletionID)
	}
	_, roomUpdated, err := s.instances.CompleteInstance(ctx, instanceID, s.completionNotifier)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("game completion notification or cleanup failed", "game_instance_id", instanceID, "room_id", completion.RoomID, "completion_id", completion.CompletionID, "error", err)
		}
		return err
	}
	if s.logger != nil {
		s.logger.Info("Gateway acknowledged game completion", "game_instance_id", completion.InstanceID, "room_id", completion.RoomID, "completion_id", completion.CompletionID, "room_updated", roomUpdated)
		s.logger.Info("game instance cleanup completed", "game_instance_id", completion.InstanceID, "room_id", completion.RoomID)
	}
	return nil
}
