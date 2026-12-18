package protocol

const (
	ErrCodeInvalidMessage  = "INVALID_MESSAGE"
	ErrCodeUnauthenticated = "UNAUTHENTICATED"
	ErrCodeRateLimited     = "RATE_LIMITED"
	ErrCodeForbidden       = "FORBIDDEN"
	ErrCodeNotFound        = "NOT_FOUND"
	ErrCodeInternal        = "INTERNAL_ERROR"
	ErrCodeAuthentication  = "AUTHENTICATION_FAILED"

	ErrCodeVersionMismatch = "VERSION_MISMATCH"
	ErrCodeServerClosed    = "SERVER_CLOSED_ERROR"
)
