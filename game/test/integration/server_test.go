package instance_test

import (
	"context"
	"errors"
	"testing"

	"game/internal/config"
	"game/internal/instance"
	appserver "game/internal/server"
)

func TestMainServerStopsInstancesWhenGRPCStartupFails(t *testing.T) {
	server := appserver.New(config.Config{
		Server: config.ServerConfig{
			GRPC: config.GRPCConfig{Host: "invalid host", Port: 50051},
		},
	}, nil)

	manager := server.InstanceManager()
	created, err := manager.CreateInstance("server-owned-instance")
	if err != nil {
		t.Fatalf("CreateInstance() error = %v", err)
	}
	if manager.GetInstanceCount() != 1 {
		t.Fatalf("instance count before Run() = %d, want 1", manager.GetInstanceCount())
	}

	if err := server.Run(context.Background()); err == nil {
		t.Fatal("Run() with invalid listener address succeeded, want error")
	}
	if created.GetState() != instance.StateStopped {
		t.Fatalf("instance state after server Run() = %v, want Stopped", created.GetState())
	}
	if _, err := manager.CreateInstance("after-shutdown"); !errors.Is(err, instance.ErrManagerClosed) {
		t.Fatalf("CreateInstance() after server shutdown error = %v, want ErrManagerClosed", err)
	}
}
