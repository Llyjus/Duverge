package handler

import (
	"log"
	"time"

	"github.com/redis/go-redis/v9"

	authservice "gateway/internal/service/auth"
	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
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

	frames := bucket{tokens: 100, last: time.Now()}
	chats := bucket{tokens: 6, last: time.Now()}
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
		now := time.Now()
		if !frames.allow(now, 60, 100) || (err == nil && msg.Type == "chat" && !chats.allow(now, 3, 6)) {
			_ = processor.writer.Error(protocol.ErrCodeRateLimited, "消息发送过快")
			return
		}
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

// Each bucket is owned by the connection's single read loop.
type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) allow(now time.Time, rate, burst float64) bool {
	b.tokens = min(burst, b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
