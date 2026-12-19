package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"game/internal/instance"
	"game/internal/team"
	gamev1 "game/proto/gateway/gen"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	ErrNoGatewayStream = errors.New("no Gateway stream is connected")
	ErrCompletionAck   = errors.New("Gateway did not handle game completion")
)

type completionAckResult struct {
	ack *gamev1.GameCompletionAck
}

// CompletionStreams routes completion events through active Gateway bidi
// streams and waits for the corresponding Gateway acknowledgement.
type CompletionStreams struct {
	mu       sync.Mutex
	streams  map[string]*GatewayStream
	lastUsed string
}

type GatewayStream struct {
	gatewayID string
	send      func(*gamev1.GameMessage) error
	sendMu    sync.Mutex
	done      chan struct{}
	closeOnce sync.Once
	pendingMu sync.Mutex
	pending   map[string]chan completionAckResult
}

func NewCompletionStreams() *CompletionStreams {
	return &CompletionStreams{streams: make(map[string]*GatewayStream)}
}

func (h *CompletionStreams) Register(gatewayID string, send func(*gamev1.GameMessage) error) (*GatewayStream, error) {
	if gatewayID == "" || send == nil {
		return nil, errors.New("Gateway ID and stream sender are required")
	}
	session := &GatewayStream{gatewayID: gatewayID, send: send, done: make(chan struct{}), pending: make(map[string]chan completionAckResult)}
	h.mu.Lock()
	previous := h.streams[gatewayID]
	h.streams[gatewayID] = session
	h.mu.Unlock()
	if previous != nil {
		previous.close()
	}
	return session, nil
}

func (h *CompletionStreams) Unregister(session *GatewayStream) {
	if session == nil {
		return
	}
	h.mu.Lock()
	if h.streams[session.gatewayID] == session {
		delete(h.streams, session.gatewayID)
	}
	h.mu.Unlock()
	session.close()
}

func (h *CompletionStreams) Acknowledge(session *GatewayStream, ack *gamev1.GameCompletionAck) bool {
	if session == nil || ack == nil || ack.GetCompletionId() == "" {
		return false
	}
	session.pendingMu.Lock()
	response := session.pending[ack.GetCompletionId()]
	session.pendingMu.Unlock()
	if response == nil {
		return false
	}
	select {
	case response <- completionAckResult{ack: ack}:
		return true
	default:
		return false
	}
}

func (h *CompletionStreams) NotifyGameCompleted(ctx context.Context, completion instance.Completion) (bool, error) {
	if completion.CompletionID == "" || completion.InstanceID == "" || completion.RoomID == "" {
		return false, errors.New("completion ID, instance ID, and room ID are required")
	}
	session := h.nextStream()
	if session == nil {
		return false, ErrNoGatewayStream
	}
	if completion.Settlement != "" {
		if err := h.broadcastSettlement(completion); err != nil {
			return false, err
		}
	}
	response := make(chan completionAckResult, 1)
	session.pendingMu.Lock()
	if _, exists := session.pending[completion.CompletionID]; exists {
		session.pendingMu.Unlock()
		return false, fmt.Errorf("completion %q is already pending on Gateway stream", completion.CompletionID)
	}
	session.pending[completion.CompletionID] = response
	session.pendingMu.Unlock()
	defer func() {
		session.pendingMu.Lock()
		delete(session.pending, completion.CompletionID)
		session.pendingMu.Unlock()
	}()

	message := &gamev1.GameMessage{
		MessageId:       completion.CompletionID,
		ProtocolVersion: 1,
		SentAt:          timestamppb.New(time.Now().UTC()),
		Body: &gamev1.GameMessage_GameCompleted{GameCompleted: &gamev1.GameCompleted{
			CompletionId:          completion.CompletionID,
			InstanceId:            completion.InstanceID,
			RoomId:                completion.RoomID,
			CompletedAtUnixMillis: completion.CompletedAt.UnixMilli(),
			Settlement:            []byte(completion.Settlement),
		}},
	}
	if err := session.Send(message); err != nil {
		return false, fmt.Errorf("send completion to Gateway %q: %w", session.gatewayID, err)
	}
	select {
	case result := <-response:
		if !result.ack.GetHandled() {
			return false, fmt.Errorf("%w: retryable=%t: %s", ErrCompletionAck, result.ack.GetRetryable(), result.ack.GetErrorMessage())
		}
		return result.ack.GetRoomUpdated(), nil
	case <-session.done:
		return false, ErrNoGatewayStream
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (h *CompletionStreams) nextStream() *GatewayStream {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]string, 0, len(h.streams))
	for id := range h.streams {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	for _, id := range ids {
		if id > h.lastUsed {
			h.lastUsed = id
			return h.streams[id]
		}
	}
	h.lastUsed = ids[0]
	return h.streams[ids[0]]
}

func (s *GatewayStream) Send(message *gamev1.GameMessage) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return s.send(message)
}

func (s *GatewayStream) close() { s.closeOnce.Do(func() { close(s.done) }) }

// Deliver to every connected gateway before Room releases membership.
// A retry uses the frozen payload and the same completion ID.
func (h *CompletionStreams) broadcastSettlement(c instance.Completion) error {
	var result instance.Settlement
	if json.Unmarshal([]byte(c.Settlement), &result) != nil || result.ID != c.CompletionID {
		return errors.New("invalid settlement")
	}
	users := make([]string, 0, len(result.Players))
	for _, p := range result.Players {
		users = append(users, p.User)
	}
	if _, err := team.New(result.Mode, users); err != nil || result.Mode == "" {
		return errors.New("invalid settlement roster")
	}
	h.mu.Lock()
	streams := make([]*GatewayStream, 0, len(h.streams))
	for _, s := range h.streams {
		streams = append(streams, s)
	}
	h.mu.Unlock()
	b := &gamev1.Broadcast{InstanceId: c.InstanceID, TargetUserIds: users, Topic: "gameSettlement", Payload: []byte(c.Settlement)}
	for _, s := range streams {
		if err := s.Send(&gamev1.GameMessage{ProtocolVersion: 1, SentAt: timestamppb.Now(), Body: &gamev1.GameMessage_Broadcast{Broadcast: b}}); err != nil {
			return err
		}
	}
	return nil
}
