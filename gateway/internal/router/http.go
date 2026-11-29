package router

import (
	"gateway/internal/client/room"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	"gateway/internal/service/html/health"
	"gateway/internal/service/html/login"
	"gateway/internal/service/html/room/endGame"
	rm "gateway/internal/service/html/room/room"
	"gateway/internal/service/html/room/user"
	prep "gateway/internal/service/html/room/userPreparation"
	"gateway/internal/service/html/sessionLogin"
	"net/http"
	"time"

	redis "github.com/redis/go-redis/v9"
)

func NewHTTPRouter(userDataClient *userdata.Client,
	redisClient *redis.Client,
	roomClient *room.Client,
	requestTimeout time.Duration,
) http.Handler {
	mux := http.NewServeMux()

	// Request timeout is configured centrally; health checks stay lightweight and
	// do not need an additional request deadline.
	policy := RoutePolicy{Timeout: requestTimeout}
	RegisterRoute(mux, "/login", login.HandleLogin(userDataClient, redisClient), policy)
	RegisterRoute(mux, "/health", http.HandlerFunc(health.HandleHealth), RoutePolicy{})

	RegisterRoute(mux, "/login_session", sessionLogin.HandleLoginSession(redisClient), policy)

	// createRoom
	RegisterRoute(mux, "/room/user", user.HandleRoom(roomClient, redisClient), policy)

	// setPreparation
	RegisterRoute(mux, "/room/userPreparation", prep.HandleRoom(roomClient, redisClient), policy)

	// endGame
	RegisterRoute(mux, "/room/endGame", endGame.HandleRoom(roomClient, redisClient), policy)

	// getRoomInfo, joinRoom, leaveRoom, startGame
	RegisterRoute(mux, "/room/room", rm.HandleRoom(roomClient, redisClient), policy)
	return mux
}

// RoutePolicy describes middleware policies applied when registering one route.
type RoutePolicy struct {
	Timeout time.Duration
}

// RegisterRoute applies the route's middleware and registers it on mux.
func RegisterRoute(mux *http.ServeMux, pattern string, handler http.Handler, policy RoutePolicy) {
	mux.Handle(pattern, middleware.Timeout(policy.Timeout, handler))
}
