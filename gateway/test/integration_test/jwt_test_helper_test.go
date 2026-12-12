package integrationtest

import (
	"testing"
	"time"

	"gateway/internal/service/auth"
)

func testJWTService(t *testing.T) *auth.JWTService {
	t.Helper()
	service, err := auth.NewJWTService(auth.JWTConfig{
		Secret: []byte("integration-test-secret-with-at-least-32-bytes"),
		Issuer: "gateway-test", Audience: "game-test", TTL: 15 * time.Minute,
		Algorithm: auth.SigningAlgorithmHS256,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}
