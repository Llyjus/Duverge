package router

import (
	"gateway/internal/adapter/redisstore"
	gameclient "gateway/internal/client/game"
	"gateway/internal/client/room"
	"gateway/internal/client/userdata"
	"gateway/internal/middleware"
	"gateway/internal/service/auth"
	authhttp "gateway/internal/service/html/auth"
	"gateway/internal/service/html/health"
	"gateway/internal/service/html/login"
	rm "gateway/internal/service/html/room/room"
	"gateway/internal/service/html/room/user"
	prep "gateway/internal/service/html/room/userPreparation"
	"gateway/internal/service/html/sessionLogin"
	"gateway/internal/service/tcp/connection"
	"net/http"
	"time"

	redis "github.com/redis/go-redis/v9"
)

func NewHTTPRouter(userDataClient *userdata.Client,
	redisClient *redis.Client,
	roomClient *room.Client,
	requestTimeout time.Duration,
	tokens *auth.JWTService,
	refreshTokens *auth.RefreshTokenManager,
	connections *connection.ConnectionManager,
	games ...*gameclient.Client,
) http.Handler {
	mux := http.NewServeMux()
	sessions := redisstore.NewHTTPStore(redisClient)
	rooms := room.LeagueRooms{Client: roomClient}
	if userDataClient != nil {
		rooms.Progress = userDataClient
	}

	// Request timeout is configured centrally; health checks stay lightweight and
	// do not need an additional request deadline.
	policy := RoutePolicy{Timeout: requestTimeout}
	RegisterRoute(mux, "/login", login.NewHandler(userDataClient, sessions, tokens, refreshTokens).WithRateLimits(redisClient), policy)
	RegisterRoute(mux, "/health", http.HandlerFunc(health.HandleHealth), RoutePolicy{})
	RegisterRoute(mux, "/auth/refresh", authhttp.NewRefreshHandler(refreshTokens), policy)
	RegisterRoute(mux, "/auth/logout", authhttp.NewLogoutHandler(refreshTokens, connections), policy)

	RegisterRoute(mux, "/chat/conversations", middleware.JWT(tokens, chatConversations(userDataClient)), policy)
	RegisterRoute(mux, "/chat/history", middleware.JWT(tokens, chatHistory(userDataClient)), policy)
	RegisterRoute(mux, "/chat/read", middleware.JWT(tokens, chatRead(userDataClient)), policy)
	RegisterRoute(mux, "/characters/catalog", middleware.JWT(tokens, http.HandlerFunc(characterCatalog)), policy)
	RegisterRoute(mux, "/mail/list", middleware.JWT(tokens, mailList(userDataClient)), policy)
	for _, action := range []string{"read", "claim", "delete-read"} {
		RegisterRoute(mux, "/mail/"+action, middleware.JWT(tokens, mailChange(userDataClient, sessions, action)), policy)
	}
	RegisterRoute(mux, "/inventory/cosmetics", middleware.JWT(tokens, cosmeticList(userDataClient)), policy)
	RegisterRoute(mux, "/inventory/list", middleware.JWT(tokens, inventoryList(userDataClient)), policy)
	RegisterRoute(mux, "/wallet/balance", middleware.JWT(tokens, walletBalance(userDataClient)), policy)
	RegisterRoute(mux, "/friends/presence", middleware.JWT(tokens, friendList(userDataClient, redisClient, "presence")), policy)
	RegisterRoute(mux, "/friends/list", middleware.JWT(tokens, friendList(userDataClient, redisClient, "friends")), policy)
	RegisterRoute(mux, "/friends/requests", middleware.JWT(tokens, friendList(userDataClient, redisClient, "incoming")), policy)
	for _, action := range []string{"apply", "respond", "remove"} {
		RegisterRoute(mux, "/friends/"+action, middleware.JWT(tokens, friendChange(userDataClient, sessions, action)), policy)
	}

	RegisterRoute(mux, "/rank/position", middleware.JWT(tokens, playerStats(userDataClient, false)), policy)
	RegisterRoute(mux, "/matches/recent", middleware.JWT(tokens, playerStats(userDataClient, true)), policy)
	RegisterRoute(mux, "/players/profile", middleware.JWT(tokens, playerDirectory(userDataClient, redisClient, false)), policy)
	RegisterRoute(mux, "/players/search", middleware.JWT(tokens, playerDirectory(userDataClient, redisClient, true)), policy)
	RegisterRoute(mux, "/lobby/me", middleware.JWT(tokens, lobbyMe(userDataClient)), policy)

	RegisterRoute(mux, "/login_session", middleware.JWTWithLegacyBodyToken(tokens, sessionLogin.NewHandler()), policy)

	RegisterRoute(mux, "/profile/themes", middleware.JWT(tokens, themes(redisClient, userDataClient)), policy)
	RegisterRoute(mux, "/profile/squads", middleware.JWT(tokens, squads(redisClient)), policy)

	// createRoom
	RegisterRoute(mux, "/room/user", middleware.JWTWithLegacyBodyToken(tokens, user.NewHandler(rooms, sessions)), policy)

	// setPreparation
	RegisterRoute(mux, "/room/userPreparation", middleware.JWTWithLegacyBodyToken(tokens, prep.NewHandler(roomClient, sessions)), policy)

	// getRoomInfo, joinRoom, leaveRoom, startGame
	RegisterRoute(mux, "/room/room", middleware.JWTWithLegacyBodyToken(tokens, rm.NewHandler(rooms, sessions, games...).WithPlayerIDs(userDataClient)), policy)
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
