package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"gateway/internal/service/auth"
)

const legacyHTTPBodyLimit = 1 << 20

type userIDContextKey struct{}

func UserIDFromContext(ctx context.Context) (string, bool) {
	userID, ok := ctx.Value(userIDContextKey{}).(string)
	return userID, ok && userID != ""
}

func JWT(tokens *auth.JWTService, next http.Handler) http.Handler {
	return jwtMiddleware(tokens, next, false)
}

// JWTWithLegacyBodyToken accepts the old JSON sessionId field as a
// compatibility carrier. Its value is now a JWT, never a Redis session ID.
// Authorization: Bearer takes precedence whenever the header is present.
func JWTWithLegacyBodyToken(tokens *auth.JWTService, next http.Handler) http.Handler {
	return jwtMiddleware(tokens, next, true)
}

func jwtMiddleware(tokens *auth.JWTService, next http.Handler, allowLegacyBodyToken bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tokens == nil {
			writeUnauthorized(w)
			return
		}

		authorization := r.Header.Get("Authorization")
		token, err := bearerToken(authorization)
		if authorization == "" && allowLegacyBodyToken {
			var parsed bool
			token, parsed, err = legacyBodyToken(r)
			if err != nil {
				if err == errMalformedLegacyBody {
					next.ServeHTTP(w, r)
					return
				}
				if err == errLegacyBodyTooLarge {
					http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
					return
				}
			}
			if !parsed {
				writeUnauthorized(w)
				return
			}
		} else if err != nil {
			writeUnauthorized(w)
			return
		}

		claims, err := tokens.Validate(token)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		ctx := context.WithValue(r.Context(), userIDContextKey{}, claims.Subject)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func bearerToken(header string) (string, error) {
	if header == "" {
		return "", auth.ErrTokenMissing
	}
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", auth.ErrTokenMalformed
	}
	return parts[1], nil
}

var (
	errMalformedLegacyBody = &legacyBodyError{message: "malformed body"}
	errLegacyBodyTooLarge  = &legacyBodyError{message: "body too large"}
)

type legacyBodyError struct{ message string }

func (e *legacyBodyError) Error() string { return e.message }

func legacyBodyToken(r *http.Request) (string, bool, error) {
	if r.Body == nil {
		return "", false, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, legacyHTTPBodyLimit+1))
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return "", false, err
	}
	if len(body) > legacyHTTPBodyLimit {
		return "", false, errLegacyBodyTooLarge
	}
	var request struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		return "", false, errMalformedLegacyBody
	}
	return strings.TrimSpace(request.SessionID), true, nil
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="gateway"`)
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}
