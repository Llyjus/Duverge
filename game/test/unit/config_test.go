package instance_test

import (
	"os"
	"path/filepath"
	"testing"

	"game/internal/config"
)

func TestLoadGameGRPCConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.yaml")
	contents := "server:\n  grpc:\n    host: 0.0.0.0\n    port: 26531\n"
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.GRPC.Host != "0.0.0.0" || cfg.Server.GRPC.Port != 26531 {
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

func TestMatchDurationConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  grpc:\n    host: localhost\n    port: 26531\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"-1s", "invalid"} {
		t.Setenv("GAME_MATCH_DURATION", raw)
		if _, err := config.Load(path); err == nil {
			t.Fatal("accepted duration", raw)
		}
	}
	for _, raw := range []string{"", "0s"} {
		t.Setenv("GAME_MATCH_DURATION", raw)
		cfg, err := config.Load(path)
		if err != nil || cfg.MatchDuration != 0 || cfg.DrainTimeout <= 0 {
			t.Fatal(cfg, err)
		}
	}
	t.Setenv("GAME_MATCH_DURATION", "90s")
	cfg, err := config.Load(path)
	if err != nil || cfg.MatchDuration.Seconds() != 90 {
		t.Fatal(cfg, err)
	}
}

func TestMemoryModeConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "game.yaml")
	if err := os.WriteFile(path, []byte("server:\n  grpc:\n    host: localhost\n    port: 26531\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAME_MATCH_DURATION", "20m")
	t.Setenv("GAME_DRAIN_TIMEOUT", "")
	t.Setenv("GAME_STATE_MODE", "")
	cfg, err := config.Load(path)
	if err != nil || cfg.StateMode != "memory" || cfg.DrainTimeout.Seconds() != 1215 {
		t.Fatal(cfg, err)
	}
	t.Setenv("GAME_STATE_MODE", "checkpoint")
	t.Setenv("GAME_DRAIN_TIMEOUT", "5s")
	cfg, err = config.Load(path)
	if err != nil || cfg.StateMode != "checkpoint" || cfg.DrainTimeout.Seconds() != 5 {
		t.Fatal(cfg, err)
	}
	t.Setenv("GAME_DRAIN_TIMEOUT", "0s")
	if _, err = config.Load(path); err == nil {
		t.Fatal("accepted zero timeout")
	}
	t.Setenv("GAME_DRAIN_TIMEOUT", "")
	t.Setenv("GAME_STATE_MODE", "invalid")
	if _, err = config.Load(path); err == nil {
		t.Fatal("accepted invalid mode")
	}
}
