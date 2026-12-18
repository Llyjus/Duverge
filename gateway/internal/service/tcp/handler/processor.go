package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"gateway/internal/adapter/redisstore"
	"github.com/redis/go-redis/v9"

	authservice "gateway/internal/service/auth"
	"gateway/internal/service/tcp/auth"
	"gateway/internal/service/tcp/chat"
	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/heartbeat"
	"gateway/internal/service/tcp/protocol"
)

// Authenticator performs authentication without owning connection I/O.
type Authenticator interface {
	Authenticate(context.Context, *connection.Session, []byte) error
}

// RequestDispatcher routes authenticated business messages without managing
// the connection lifecycle or writing responses.
type RequestDispatcher interface {
	Dispatch(context.Context, *connection.Session, protocol.Message) DispatchResult
}

type DispatchResult struct {
	Respond   bool
	Success   bool
	ErrorCode string
	Detail    string
}

// Processor coordinates per-message validation, authentication, dispatch and
// response writing for a single session.
type Processor struct {
	session          *connection.Session
	authenticator    Authenticator
	dispatcher       RequestDispatcher
	operationTimeout time.Duration
	writer           responseWriter
}

func NewProcessor(
	session *connection.Session,
	authenticator Authenticator,
	dispatcher RequestDispatcher,
	operationTimeout time.Duration,
) *Processor {
	return &Processor{
		session:          session,
		authenticator:    authenticator,
		dispatcher:       dispatcher,
		operationTimeout: operationTimeout,
		writer:           responseWriter{session: session},
	}
}

// Process handles one decoded message. It returns false when the connection
// should close, matching the existing behavior for version and auth failures.
func (p *Processor) Process(msg protocol.Message) bool {
	if protocolErr := ValidateMessage(msg); protocolErr != nil {
		log.Printf("[TCP] unsupported message version: %v", msg.Version)
		if err := p.writer.Error(protocolErr.Code, protocolErr.Detail); err != nil {
			log.Printf("[TCP] failed to send version mismatch response: %v", err)
		}
		return !protocolErr.Close
	}

	if !p.session.AuthStatus {
		return p.processUnauthenticated(msg)
	}
	if msg.Type == "auth" {
		log.Println("[TCP] connection is already authenticated")
		if err := p.writer.Error(protocol.ErrCodeForbidden, "连接已认证，禁止重复认证"); err != nil {
			log.Printf("[TCP] failed to send auth error response: %v", err)
			return false
		}
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), p.operationTimeout)
	result := p.dispatcher.Dispatch(ctx, p.session, msg)
	cancel()
	if !result.Respond {
		return true
	}
	var err error
	if result.Success {
		err = p.writer.Success(msg.RequestID)
	} else {
		err = p.writer.Error(result.ErrorCode, result.Detail)
	}
	if err != nil {
		log.Printf("[TCP] failed to write request response: %v", err)
		return false
	}
	return true
}

// HandleDecodeError writes the matching wire error. It returns true only for
// malformed JSON, which is recoverable because the frame boundary is intact.
func (p *Processor) HandleDecodeError(err error) bool {
	if errors.Is(err, ErrInvalidJSON) {
		log.Printf("[TCP] invalid message: %v", err)
		if writeErr := p.writer.Error(protocol.ErrCodeInvalidMessage, "非法消息格式"); writeErr != nil {
			log.Printf("[TCP] failed to send invalid message response: %v", writeErr)
			return false
		}
		return true
	}

	log.Printf("[TCP] failed to read message: %v", err)
	code, detail := mapConnectionError(err)
	if writeErr := p.writer.Error(code, detail); writeErr != nil {
		log.Printf("[TCP] failed to send close message: %v", writeErr)
	}
	return false
}

func (p *Processor) processUnauthenticated(msg protocol.Message) bool {
	if msg.Type != "auth" {
		if err := p.writer.Error(protocol.ErrCodeUnauthenticated, "请先进行身份验证"); err != nil {
			log.Printf("[TCP] failed to send unauthenticated response: %v", err)
			return false
		}
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), p.operationTimeout)
	err := p.authenticator.Authenticate(ctx, p.session, msg.Data)
	cancel()
	if err != nil {
		log.Printf("[TCP] authentication failed: %v", err)
		code, detail := mapAuthError(err)
		if writeErr := p.writer.Error(code, detail); writeErr != nil {
			log.Printf("[TCP] failed to send authentication error response: %v", writeErr)
		}
		return false
	}

	if p.session.ResumeRoom != "" {
		data, _ := json.Marshal(map[string]string{"room_id": p.session.ResumeRoom, "instance_id": p.session.ResumeInstance})
		body, _ := json.Marshal(protocol.Packet{Version: protocol.Version, Type: "response", Success: true, Data: data})
		return p.session.WriteMessage(body) == nil
	}
	if err := p.writer.Success(msg.RequestID); err != nil {
		log.Printf("[TCP] failed to send authentication success response: %v", err)
		return false
	}
	return true
}

type tcpAuthenticator struct {
	manager     *connection.ConnectionManager
	redisClient *redis.Client
	tokens      *authservice.JWTService
}

func (a tcpAuthenticator) Authenticate(ctx context.Context, session *connection.Session, data []byte) error {
	return auth.Authenticate(session, a.manager, a.redisClient, ctx, data, a.tokens, redisstore.NewRefreshTokenStore(a.redisClient))
}

type tcpDispatcher struct {
	manager     *connection.ConnectionManager
	redisClient *redis.Client
}

func (d tcpDispatcher) Dispatch(ctx context.Context, session *connection.Session, msg protocol.Message) DispatchResult {
	switch msg.Type {
	case "chat":
		log.Printf("[TCP] received chat message from %s", session.UserID)
		err := chat.HandleChat(session.UserID, d.manager, d.redisClient, ctx, msg.Data)
		if err != nil {
			log.Printf("[TCP] failed to handle chat message: %v", err)
			code, detail := mapChatError(err)
			return DispatchResult{Respond: true, ErrorCode: code, Detail: detail}
		}
		return DispatchResult{Respond: true, Success: true}

	case "heartbeat":
		log.Printf("[TCP] received heartbeat from %s", session.UserID)
		err := heartbeat.HandleHeartbeat(session, d.redisClient, ctx)
		if err != nil {
			log.Printf("[TCP] failed to handle heartbeat message: %v", err)
			return DispatchResult{Respond: true, ErrorCode: protocol.ErrCodeInternal, Detail: "内部服务器错误"}
		}
		return DispatchResult{Respond: true, Success: true}

	case "game":
		if d.manager.Game == nil {
			return DispatchResult{Respond: true, ErrorCode: protocol.ErrCodeInternal, Detail: "Game unavailable"}
		}
		if err := d.manager.Game(ctx, session, msg); err != nil {
			return DispatchResult{Respond: true, ErrorCode: protocol.ErrCodeInvalidMessage, Detail: err.Error()}
		}
		return DispatchResult{}

	default:
		log.Printf("[TCP] unsupported message type: %v", msg.Type)
		return DispatchResult{Respond: true, ErrorCode: protocol.ErrCodeInvalidMessage, Detail: "不支持的消息类型"}
	}
}
