package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"

	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
)

var ErrInvalidJSON = errors.New("invalid TCP message JSON")

// DecodeMessage reads exactly one framed message and decodes its JSON payload.
// Framing remains delegated to connection.ReadMessage, which uses io.ReadFull.
func DecodeMessage(conn net.Conn) (protocol.Message, error) {
	body, err := connection.ReadMessage(conn)
	if err != nil {
		return protocol.Message{}, err
	}
	var msg protocol.Message
	if err := json.Unmarshal(body, &msg); err != nil {
		return protocol.Message{}, fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}
	return msg, nil
}
