package handler

import "gateway/internal/service/tcp/protocol"

// ProtocolError contains the existing wire error for a protocol-level failure.
type ProtocolError struct {
	Code   string
	Detail string
	Close  bool
}

// ValidateMessage performs connection-level protocol validation. Message type
// and payload validation remain with authentication and business handlers.
func ValidateMessage(msg protocol.Message) *ProtocolError {
	if msg.Version != protocol.Version {
		return &ProtocolError{
			Code:   protocol.ErrCodeVersionMismatch,
			Detail: "不支持的消息版本",
			Close:  true,
		}
	}
	return nil
}
