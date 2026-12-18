package unittest

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"gateway/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
)

const unitJWTSecret = "unit-test-secret-with-more-than-thirty-two-bytes"

func TestJWTIssueSetsClaimsAndValidateReturnsIdentity(t *testing.T) {
	service := testTokenService(t)
	issued, err := service.Issue("player-42")
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if issued.Value == "" || issued.ExpiresAt.IsZero() || issued.ExpiresIn != time.Minute {
		t.Fatalf("incomplete issued token metadata: %+v", issued)
	}
	claims, err := service.Validate(issued.Value)
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if claims.Subject != "player-42" || claims.Issuer != "gateway-test" ||
		len(claims.Audience) != 1 || claims.Audience[0] != "game-test" || claims.ID == "" ||
		claims.IssuedAt == nil || claims.ExpiresAt == nil || !claims.ExpiresAt.Time.After(claims.IssuedAt.Time) {
		t.Fatalf("unexpected JWT claims: %+v", claims.RegisteredClaims)
	}
}

func TestJWTConfigurationValidationAndNormalization(t *testing.T) {
	base := auth.JWTConfig{Secret: []byte(unitJWTSecret), Issuer: "iss", Audience: "aud", TTL: time.Minute, Algorithm: auth.SigningAlgorithmHS256}
	tests := []struct {
		name string
		edit func(*auth.JWTConfig)
	}{
		{"short secret", func(c *auth.JWTConfig) { c.Secret = []byte("short") }},
		{"missing issuer", func(c *auth.JWTConfig) { c.Issuer = " " }},
		{"missing audience", func(c *auth.JWTConfig) { c.Audience = "" }},
		{"non-positive TTL", func(c *auth.JWTConfig) { c.TTL = 0 }},
		{"unsupported algorithm", func(c *auth.JWTConfig) { c.Algorithm = "HS384" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := base
			test.edit(&cfg)
			if _, err := auth.NewJWTService(cfg); !errors.Is(err, auth.ErrJWTConfiguration) {
				t.Fatalf("NewJWTService() error = %v, want ErrJWTConfiguration", err)
			}
		})
	}
	service, err := auth.NewJWTService(auth.JWTConfig{Secret: []byte(unitJWTSecret), Issuer: " issuer ", Audience: " audience ", TTL: time.Minute})
	if err != nil {
		t.Fatalf("NewJWTService() error = %v", err)
	}
	issued, err := service.Issue(" account-with-boundary-spaces ")
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	claims, err := service.Validate(issued.Value)
	if err != nil || claims.Subject != " account-with-boundary-spaces " || claims.Issuer != "issuer" || claims.Audience[0] != "audience" {
		t.Fatalf("normalization changed identity/configuration: claims=%+v err=%v", claims, err)
	}
	if _, err := service.Issue("  "); !errors.Is(err, auth.ErrTokenClaims) {
		t.Fatalf("Issue(empty subject) error = %v, want ErrTokenClaims", err)
	}
}

func TestJWTServiceEnvironmentConfiguration(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	if _, err := auth.NewJWTServiceFromEnv(); !errors.Is(err, auth.ErrJWTConfiguration) {
		t.Fatalf("missing secret error = %v", err)
	}
	t.Setenv("JWT_SECRET", unitJWTSecret)
	t.Setenv("JWT_ISSUER", "env-issuer")
	t.Setenv("JWT_AUDIENCE", "env-audience")
	t.Setenv("JWT_ACCESS_TOKEN_TTL", "bad")
	if _, err := auth.NewJWTServiceFromEnv(); !errors.Is(err, auth.ErrJWTConfiguration) {
		t.Fatalf("invalid TTL error = %v", err)
	}
	t.Setenv("JWT_ACCESS_TOKEN_TTL", "2m")
	t.Setenv("JWT_SIGNING_ALGORITHM", "HS384")
	if _, err := auth.NewJWTServiceFromEnv(); !errors.Is(err, auth.ErrJWTConfiguration) {
		t.Fatalf("invalid algorithm error = %v", err)
	}
	t.Setenv("JWT_SIGNING_ALGORITHM", "HS256")
	service, err := auth.NewJWTServiceFromEnv()
	if err != nil {
		t.Fatalf("NewJWTServiceFromEnv() error = %v", err)
	}
	issued, err := service.Issue("environment-user")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := service.Validate(issued.Value)
	if err != nil || claims.Issuer != "env-issuer" || claims.Audience[0] != "env-audience" || issued.ExpiresIn != 2*time.Minute {
		t.Fatalf("environment configuration ignored: claims=%+v issued=%+v err=%v", claims, issued, err)
	}
}

func TestJWTServiceEnvironmentDefaults(t *testing.T) {
	t.Setenv("JWT_SECRET", unitJWTSecret)
	t.Setenv("JWT_ISSUER", " ")
	t.Setenv("JWT_AUDIENCE", "")
	t.Setenv("JWT_ACCESS_TOKEN_TTL", "")
	t.Setenv("JWT_SIGNING_ALGORITHM", "")
	service, err := auth.NewJWTServiceFromEnv()
	if err != nil {
		t.Fatalf("NewJWTServiceFromEnv() error = %v", err)
	}
	issued, err := service.Issue("environment-user")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := service.Validate(issued.Value)
	if err != nil || claims.Issuer != "gateway" || claims.Audience[0] != "game-server" || issued.ExpiresIn != 15*time.Minute {
		t.Fatalf("environment defaults ignored: claims=%+v issued=%+v err=%v", claims, issued, err)
	}
}

func TestJWTValidationRejectsInvalidClaimsAndSignatures(t *testing.T) {
	service := testTokenService(t)
	valid := func() auth.JWTClaims {
		now := time.Now().UTC()
		return auth.JWTClaims{RegisteredClaims: jwt.RegisteredClaims{
			Subject: "player", Issuer: "gateway-test", Audience: jwt.ClaimStrings{"game-test"},
			ID: "jti-1", IssuedAt: jwt.NewNumericDate(now.Add(-time.Minute)), ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
		}}
	}
	wrongIssuer := valid()
	wrongIssuer.Issuer = "another-issuer"
	wrongAudience := valid()
	wrongAudience.Audience = jwt.ClaimStrings{"another-audience"}
	missingSubject := valid()
	missingSubject.Subject = ""
	missingID := valid()
	missingID.ID = ""
	missingIssuedAt := valid()
	missingIssuedAt.IssuedAt = nil
	missingExpiration := valid()
	missingExpiration.ExpiresAt = nil
	expired := valid()
	expired.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	futureIssued := valid()
	futureIssued.IssuedAt = jwt.NewNumericDate(time.Now().Add(time.Hour))
	futureIssued.ExpiresAt = jwt.NewNumericDate(time.Now().Add(2 * time.Hour))

	tests := []struct {
		name  string
		token string
		want  error
	}{
		{"empty", "", auth.ErrTokenMissing},
		{"malformed", "not.a.jwt", auth.ErrTokenMalformed},
		{"expired", signJWTClaims(t, expired, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenExpired},
		{"future issued-at", signJWTClaims(t, futureIssued, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenClaims},
		{"wrong issuer", signJWTClaims(t, wrongIssuer, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenIssuer},
		{"wrong audience", signJWTClaims(t, wrongAudience, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenAudience},
		{"missing subject", signJWTClaims(t, missingSubject, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenClaims},
		{"missing jti", signJWTClaims(t, missingID, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenClaims},
		{"missing iat", signJWTClaims(t, missingIssuedAt, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenClaims},
		{"missing exp", signJWTClaims(t, missingExpiration, []byte(unitJWTSecret), jwt.SigningMethodHS256), auth.ErrTokenClaims},
		{"wrong signing secret", signJWTClaims(t, valid(), []byte("another-key-with-at-least-32-bytes-long"), jwt.SigningMethodHS256), auth.ErrTokenSignature},
		{"disallowed algorithm", signJWTClaims(t, valid(), []byte(unitJWTSecret), jwt.SigningMethodHS384), auth.ErrTokenAlgorithm},
		{"unknown algorithm", base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"unknown"}`)) + ".e30.signature", auth.ErrTokenMalformed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := service.Validate(test.token)
			if !errors.Is(err, test.want) {
				t.Fatalf("Validate() error = %v, want %v", err, test.want)
			}
		})
	}

	multiAudience := valid()
	multiAudience.Audience = jwt.ClaimStrings{"another-game", "game-test"}
	if _, err := service.Validate(signJWTClaims(t, multiAudience, []byte(unitJWTSecret), jwt.SigningMethodHS256)); err != nil {
		t.Fatalf("Validate() rejected expected audience after another value: %v", err)
	}
}

func TestJWTValidationRejectsTampering(t *testing.T) {
	service := testTokenService(t)
	issued, err := service.Issue("player")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(issued.Value, ".")
	if len(parts) != 3 {
		t.Fatalf("issued JWT has %d parts", len(parts))
	}
	parts[1] = parts[1][:len(parts[1])-1] + "A"
	if _, err := service.Validate(strings.Join(parts, ".")); !errors.Is(err, auth.ErrTokenSignature) && !errors.Is(err, auth.ErrTokenMalformed) {
		t.Fatalf("tampered payload error = %v, want signature or malformed error", err)
	}
}

func signJWTClaims(t *testing.T, claims auth.JWTClaims, key []byte, method jwt.SigningMethod) string {
	t.Helper()
	token := jwt.NewWithClaims(method, claims)
	value, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign test token: %v", err)
	}
	return value
}
