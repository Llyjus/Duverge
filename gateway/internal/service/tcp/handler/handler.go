package handler

import (
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	authservice "gateway/internal/service/auth"
	"gateway/internal/service/tcp/connection"
)

// HandleConnection coordinates one persistent TCP session: deadlines, framed
// reads, message processing, and disconnect cleanup.
func HandleConnection(
	session *connection.Session,
	manager *connection.ConnectionManager,
	redisClient *redis.Client,
	timeouts connection.Timeouts,
	disconnectHandler *connection.DisconnectHandler,
	tokenServices ...*authservice.JWTService,
) {
	defer disconnectHandler.Handle(session)
	var tokens *authservice.JWTService
	if len(tokenServices) > 0 {
		tokens = tokenServices[0]
	}

	processor := NewProcessor(
		session,
		tcpAuthenticator{manager: manager, redisClient: redisClient, tokens: tokens},
		tcpDispatcher{manager: manager, redisClient: redisClient},
		timeouts.Operation,
	)
	unauthenticatedDeadline := time.Now().Add(timeouts.Unauthenticated)

	for {
		readDeadline := time.Now().Add(timeouts.Idle)
		if !session.AuthStatus && unauthenticatedDeadline.Before(readDeadline) {
			readDeadline = unauthenticatedDeadline
		}
		if err := session.Conn.SetReadDeadline(readDeadline); err != nil {
			log.Printf("[TCP] failed to set read deadline: %v", err)
			return
		}

		msg, err := DecodeMessage(session.Conn)
		if err != nil {
			if processor.HandleDecodeError(err) {
				continue
			}
			return
		}

		if !processor.Process(msg) {
			return
		}
	}
}
