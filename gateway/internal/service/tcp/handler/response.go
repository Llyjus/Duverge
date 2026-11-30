package handler

import (
	"gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/protocol"
)

type responseWriter struct{ session *connection.Session }

func (w responseWriter) Error(code, detail string) error {
	body, err := protocol.CapsulateErrorResponse(code, detail)
	if err != nil {
		return err
	}
	return w.session.WriteMessage(body)
}

func (w responseWriter) Success(requestID string) error {
	body, err := protocol.CapsulateSuccessResponse(requestID)
	if err != nil {
		return err
	}
	return w.session.WriteMessage(body)
}
