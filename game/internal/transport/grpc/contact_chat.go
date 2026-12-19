package grpc

import (
	"bytes"
	"encoding/json"
	"game/internal/instance"
	pb "game/proto/gateway/gen"
	"google.golang.org/protobuf/types/known/timestamppb"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

// Chat uses the established stream identity and its own request ID.
// It must neither spend a gameplay sequence nor broadcast a public snapshot.
func (h *GameHandler) contactChat(s *GatewayStream, i *instance.GameInstance, a *pb.PlayerAction) error {
	var msg struct {
		ID      string `json:"message_id,omitempty"`
		SentAt  int64  `json:"sent_at_unix_ms,omitempty"`
		To      string `json:"to"`
		Type    string `json:"type"`
		Content string `json:"content"`
	}
	if a.Sequence != 0 || len(a.Payload) > 60*1024 || !utf8.Valid(a.Payload) {
		return instance.ErrInvalidState
	}
	dec := json.NewDecoder(bytes.NewReader(a.Payload))
	dec.DisallowUnknownFields()
	if dec.Decode(&msg) != nil || dec.Decode(new(any)) != io.EOF || msg.Type != "text" && msg.Type != "emoji" || strings.TrimSpace(msg.Content) == "" || len(msg.Content) > 8192 {
		return instance.ErrInvalidState
	}
	gw, ok := i.ChatRoute(s.gatewayID, a.UserId, msg.To)
	if !ok {
		return instance.ErrInvalidState
	}
	h.completions.mu.Lock()
	target := h.completions.streams[gw]
	h.completions.mu.Unlock()
	if target == nil {
		return instance.ErrInvalidState
	}
	if a.ActionType == "checkContact" {
		return nil
	}
	post := map[string]any{"from": a.UserId, "to": msg.To, "type": msg.Type, "content": msg.Content}
	if msg.ID != "" && msg.SentAt > 0 {
		post["message_id"] = msg.ID
		post["sent_at_unix_ms"] = msg.SentAt
	}
	body, err := json.Marshal(post)
	if err != nil {
		return err
	}
	b := &pb.Broadcast{InstanceId: a.InstanceId, Topic: "contactChat", TargetUserIds: []string{msg.To}, Payload: body}
	return target.Send(&pb.GameMessage{ProtocolVersion: 1, SentAt: timestamppb.New(time.Now().UTC()), Body: &pb.GameMessage_Broadcast{Broadcast: b}})
}
