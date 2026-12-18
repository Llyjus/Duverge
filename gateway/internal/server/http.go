package server

import (
	"fmt"
	gameclient "gateway/internal/client/game"
	"gateway/internal/client/room"
	"gateway/internal/client/userdata"
	"gateway/internal/router"
	"gateway/internal/service/auth"
	"gateway/internal/service/tcp/connection"
	"net/http"
	"time"

	redis "github.com/redis/go-redis/v9"
)

func HttpServer(userDataClient *userdata.Client,
	redisClient *redis.Client,
	roomClient *room.Client,
	requestTimeout time.Duration,
	tokens *auth.JWTService,
	refreshTokens *auth.RefreshTokenManager,
	connections *connection.ConnectionManager,
	games ...*gameclient.Client,
) {
	// HTTP server transferred from nginx
	httpServer := &http.Server{
		Addr:    "0.0.0.0:26526",
		Handler: router.NewHTTPRouter(userDataClient, redisClient, roomClient, requestTimeout, tokens, refreshTokens, connections, games...),
	}

	go func() {
		fmt.Println("[HTTP] new thread is running...")

		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Printf("[HTTP] error: %v\n", err)
		}
	}()
}
