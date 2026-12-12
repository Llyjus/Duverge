package instance_test

import (
	"os"
	"path/filepath"
	"testing"

	"game/internal/config"
)

func TestLoadGameGRPCConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.yaml")
	contents := "server:\n  grpc:\n    host: 0.0.0.0\n    port: 50051\n"
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.GRPC.Host != "0.0.0.0" || cfg.Server.GRPC.Port != 50051 {
		t.Fatalf("loaded config=%+v", cfg)
	}
}

func TestLoadRejectsInvalidGameGRPCPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.yaml")
	if err := os.WriteFile(path, []byte("server:\n  grpc:\n    host: localhost\n    port: 70000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err == nil {
		t.Fatal("invalid Game gRPC port was accepted")
	}
}
