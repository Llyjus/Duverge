package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gateway/internal/adapter/redisstore"
	gameclient "gateway/internal/client/game"
	"gateway/internal/client/redis_client"
	"gateway/internal/client/retry"
	"gateway/internal/client/room"
	"gateway/internal/client/userdata"
	"gateway/internal/server"
	"gateway/internal/service/auth"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	fmt.Println("Gateway is running on port 26526 and 26527...")
	tokenService, err := auth.NewJWTServiceFromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error configuring JWT authentication:", err)
		os.Exit(1)
	}

	// Set the request timeout for HTTP requests, defaulting to 10 seconds if not specified in the environment variable
	requestTimeout := 10 * time.Second
	if configured := os.Getenv("GATEWAY_REQUEST_TIMEOUT"); configured != "" {
		parsed, err := time.ParseDuration(configured)
		if err != nil || parsed <= 0 {
			fmt.Printf("Invalid GATEWAY_REQUEST_TIMEOUT %q: expected a positive duration\n", configured)
			return
		}
		requestTimeout = parsed
	}
	grpcRetryPolicy, err := retry.PolicyFromEnv()
	if err != nil {
		fmt.Println(err)
		return
	}

	// Load TCP timeouts from environment variables
	tcpTimeouts, err := loadTCPTimeouts()
	if err != nil {
		fmt.Println(err)
		return
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	// Register metrics endpoint.
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())

	go func() {
		fmt.Println("Gateway metrics server running on :9091")

		if err := http.ListenAndServe(":9091", mux); err != nil {
			fmt.Println("Metrics server failed:", err)
		}
	}()

	// Create a new redis client
	redisClient := redis_client.NewClient()
	defer redisClient.Close()
	refreshTokens, err := auth.NewRefreshTokenManager(redisstore.NewRefreshTokenStore(redisClient), tokenService)
	if err != nil {
		fmt.Println("Error configuring refresh-token service:", err)
		return
	}

	// Test the Redis connection
	if err := redisClient.Ping(context.Background()).Err(); err != nil {
		fmt.Println("Warning: Redis-backed features are unavailable:", err)
	}

	// Create a new userdata client
	userDataClient, err := userdata.NewClientWithRetryPolicy("userdata:26530", grpcRetryPolicy)
	if err != nil {
		fmt.Println("Error creating userdata client:", err)
		return
	}
	defer userDataClient.Close()
	// create a new room client
	roomClient, err := room.NewClientWithRetryPolicy("room:26529", grpcRetryPolicy)
	if err != nil {
		fmt.Println("Error creating room client:", err)
		return
	}
	defer roomClient.Close()

	manager := connection.NewConnectionManager()
	manager.Identities = userDataClient
	manager.PersistPrivate = userDataClient.PersistPrivate
	var gameStream *gameclient.Client
	var cancelGame context.CancelFunc
	var gameDone chan struct{}
	gameAddress := os.Getenv("GATEWAY_GAME_GRPC_ADDR")
	if gameAddress != "" {
		gameStream, err = gameclient.NewClient(gameAddress, os.Getenv("GATEWAY_ID"), roomClient, slog.Default())
		if err != nil {
			fmt.Println("Error creating Game stream client:", err)
			return
		}
		gameStream.RecordMatchResult = userDataClient.RecordMatchResult
		tcpgame.Bind(manager, redisClient, gameStream)
		gameContext, stopGame := context.WithCancel(context.Background())
		cancelGame = stopGame
		gameDone = make(chan struct{})
		go func() {
			defer close(gameDone)
			if err := gameStream.Run(gameContext); err != nil {
				fmt.Println("Game stream stopped:", err)
			}
		}()
	}

	// Start the HTTP server

	server.HttpServer(userDataClient, redisClient, roomClient, requestTimeout, tokenService, refreshTokens, manager, gameStream)

	// Start the TCP server
	presence := room.Presence{Rooms: roomClient, Redis: redisClient}
	manager.Claim = presence.Connected
	server.TcpServer(manager, redisClient, tcpTimeouts, presence, tokenService)

	<-quit
	fmt.Println("Shutting down server...")
	if cancelGame != nil {
		cancelGame()
	}
	if gameStream != nil {
		_ = gameStream.Close()
		select {
		case <-gameDone:
		case <-time.After(2 * time.Second):
			fmt.Println("Timed out waiting for Game stream shutdown")
		}
	}
}

func loadTCPTimeouts() (connection.Timeouts, error) {
	unauthenticated, err := durationFromEnv("GATEWAY_TCP_UNAUTHENTICATED_TIMEOUT", 10*time.Second)
	if err != nil {
		return connection.Timeouts{}, err
	}
	idle, err := durationFromEnv("GATEWAY_TCP_IDLE_TIMEOUT", 45*time.Second)
	if err != nil {
		return connection.Timeouts{}, err
	}
	operation, err := durationFromEnv("GATEWAY_TCP_OPERATION_TIMEOUT", 5*time.Second)
	if err != nil {
		return connection.Timeouts{}, err
	}
	write, err := durationFromEnv("GATEWAY_TCP_WRITE_TIMEOUT", 10*time.Second)
	if err != nil {
		return connection.Timeouts{}, err
	}

	return connection.Timeouts{
		Unauthenticated: unauthenticated,
		Idle:            idle,
		Operation:       operation,
		Write:           write,
	}, nil
}

func durationFromEnv(name string, fallback time.Duration) (time.Duration, error) {
	configured := os.Getenv(name)
	if configured == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(configured)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("invalid %s %q: expected a positive duration", name, configured)
	}
	return duration, nil
}
