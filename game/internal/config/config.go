package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const DefaultMatchDuration = time.Minute

const DrainAllowance = 15 * time.Second

type Config struct {
	Rules         Rules
	StateMode     string
	DrainTimeout  time.Duration
	MatchDuration time.Duration
	Server        ServerConfig
}

type ServerConfig struct {
	GRPC GRPCConfig
}

type GRPCConfig struct {
	Host string
	Port int
}

// Load reads the small YAML subset used by the Game server configuration.
// Keeping this parser limited to the known scalar fields avoids adding a
// configuration dependency for this single-file configuration.
func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open config %q: %w", path, err)
	}
	defer file.Close()

	var cfg Config
	section := ""
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(file)
	for lineNo := 1; scanner.Scan(); lineNo++ {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if strings.HasSuffix(trimmed, ":") {
			name := strings.TrimSuffix(trimmed, ":")
			switch indent {
			case 0:
				if name != "server" {
					return Config{}, fmt.Errorf("config %q:%d: unknown section %q", path, lineNo, name)
				}
				section = name
			case 2:
				if section != "server" || name != "grpc" {
					return Config{}, fmt.Errorf("config %q:%d: expected server.grpc section", path, lineNo)
				}
				section = "grpc"
			default:
				return Config{}, fmt.Errorf("config %q:%d: invalid section indentation", path, lineNo)
			}
			continue
		}
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) != 2 || indent != 4 || section != "grpc" {
			return Config{}, fmt.Errorf("config %q:%d: expected a server.grpc setting", path, lineNo)
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if value == "" {
			return Config{}, fmt.Errorf("config %q:%d: %s must have a value", path, lineNo, key)
		}
		if seen[key] {
			return Config{}, fmt.Errorf("config %q:%d: duplicate setting %q", path, lineNo, key)
		}
		seen[key] = true
		value = strings.Trim(value, "\"'")
		switch key {
		case "host":
			cfg.Server.GRPC.Host = value
		case "port":
			port, err := strconv.Atoi(value)
			if err != nil || port < 1 || port > 65535 {
				return Config{}, fmt.Errorf("config %q:%d: port must be an integer from 1 to 65535", path, lineNo)
			}
			cfg.Server.GRPC.Port = port
		default:
			return Config{}, fmt.Errorf("config %q:%d: unknown setting %q", path, lineNo, key)
		}
	}
	if err := scanner.Err(); err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	if cfg.Server.GRPC.Host == "" || cfg.Server.GRPC.Port == 0 {
		return Config{}, fmt.Errorf("config %q: server.grpc.host and server.grpc.port are required", path)
	}
	cfg.MatchDuration = DefaultMatchDuration
	if raw := os.Getenv("GAME_MATCH_DURATION"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("GAME_MATCH_DURATION must be a positive duration, got %q", raw)
		}
		cfg.MatchDuration = d
	}
	cfg.StateMode = os.Getenv("GAME_STATE_MODE")
	switch cfg.StateMode {
	case "":
		cfg.StateMode = "memory"
	case "memory", "checkpoint":
	default:
		return Config{}, fmt.Errorf("GAME_STATE_MODE must be memory or checkpoint")
	}
	cfg.DrainTimeout = cfg.MatchDuration + DrainAllowance
	if raw := os.Getenv("GAME_DRAIN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("GAME_DRAIN_TIMEOUT must be a positive duration, got %q", raw)
		}
		cfg.DrainTimeout = d
	}
	cfg.Rules, err = loadRules()
	return cfg, err
}

type Rules struct {
	InitialFood int64
	Interval    time.Duration
	Amount      int64
}

func Defaults() Rules { return Rules{150, 30 * time.Second, 1} }
func loadRules() (Rules, error) {
	r := Defaults()
	for key, dst := range map[string]*int64{"GAME_INITIAL_FOOD": &r.InitialFood, "GAME_RECRUITMENT_AMOUNT": &r.Amount} {
		if raw := os.Getenv(key); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				return r, fmt.Errorf("%s must be a nonnegative integer", key)
			}
			*dst = v
		}
	}
	if raw := os.Getenv("GAME_RECRUITMENT_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Millisecond {
			return r, fmt.Errorf("GAME_RECRUITMENT_INTERVAL must be at least 1ms")
		}
		r.Interval = d
	}
	return r, nil
}
