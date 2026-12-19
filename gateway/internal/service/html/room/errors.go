package room

import (
	core "gateway/internal/service/httpidempotency"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
)

// MutationError returns deterministic room rejections as replayable HTTP responses.
func MutationError(err error) (core.Response, error) {
	var code int
	var message string
	switch status.Code(err) {
	case codes.InvalidArgument:
		code, message = http.StatusBadRequest, "Invalid room request"
	case codes.PermissionDenied:
		code, message = http.StatusForbidden, "Room action forbidden"
	case codes.FailedPrecondition:
		code, message = http.StatusConflict, "Room state prevents this action"
	default:
		return core.Response{}, err
	}
	return core.Response{Status: code, ContentType: "text/plain; charset=utf-8", Body: []byte(message + "\n")}, nil
}
