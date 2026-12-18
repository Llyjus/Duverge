package auth

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var (
	ErrJWTConfiguration = errors.New("invalid JWT configuration")
	ErrTokenMissing     = errors.New("access token is missing")
	ErrTokenMalformed   = errors.New("access token is malformed")
	ErrTokenSignature   = errors.New("access token signature is invalid")
	ErrTokenExpired     = errors.New("access token is expired")
	ErrTokenIssuer      = errors.New("access token issuer is invalid")
	ErrTokenAudience    = errors.New("access token audience is invalid")
	ErrTokenClaims      = errors.New("access token claims are invalid")
	ErrTokenAlgorithm   = errors.New("access token signing algorithm is invalid")
)

const SigningAlgorithmHS256 = "HS256"

type JWTConfig struct {
	Secret    []byte
	Issuer    string
	Audience  string
	TTL       time.Duration
	Algorithm string
}

type JWTClaims struct {
	jwt.RegisteredClaims
}

type IssuedToken struct {
	Value     string
	ID        string
	ExpiresAt time.Time
	ExpiresIn time.Duration
}

type JWTService struct {
	secret    []byte
	issuer    string
	audience  string
	ttl       time.Duration
	algorithm string
	now       func() time.Time
	sign      func(*jwt.Token, []byte) (string, error)
}

func NewJWTService(cfg JWTConfig) (*JWTService, error) {
	cfg.Secret = []byte(strings.TrimSpace(string(cfg.Secret)))
	if len(cfg.Secret) < 32 {
		return nil, fmt.Errorf("%w: JWT secret must contain at least 32 bytes", ErrJWTConfiguration)
	}
	if strings.TrimSpace(cfg.Issuer) == "" || strings.TrimSpace(cfg.Audience) == "" {
		return nil, fmt.Errorf("%w: issuer and audience are required", ErrJWTConfiguration)
	}
	if cfg.TTL <= 0 {
		return nil, fmt.Errorf("%w: access token TTL must be positive", ErrJWTConfiguration)
	}
	if cfg.Algorithm == "" {
		cfg.Algorithm = SigningAlgorithmHS256
	}
	if cfg.Algorithm != SigningAlgorithmHS256 {
		return nil, fmt.Errorf("%w: only HS256 is supported", ErrJWTConfiguration)
	}
	return &JWTService{
		secret:    append([]byte(nil), cfg.Secret...),
		issuer:    strings.TrimSpace(cfg.Issuer),
		audience:  strings.TrimSpace(cfg.Audience),
		ttl:       cfg.TTL,
		algorithm: cfg.Algorithm,
		now:       func() time.Time { return time.Now().UTC() },
		sign:      func(token *jwt.Token, key []byte) (string, error) { return token.SignedString(key) },
	}, nil
}

func NewJWTServiceFromEnv() (*JWTService, error) {
	secret := os.Getenv("JWT_SECRET")
	if strings.TrimSpace(secret) == "" {
		return nil, fmt.Errorf("%w: JWT_SECRET is required", ErrJWTConfiguration)
	}
	issuer := envOr("JWT_ISSUER", "gateway")
	audience := envOr("JWT_AUDIENCE", "game-server")
	algorithm := envOr("JWT_SIGNING_ALGORITHM", SigningAlgorithmHS256)
	ttl := 15 * time.Minute
	if configured := os.Getenv("JWT_ACCESS_TOKEN_TTL"); configured != "" {
		parsed, err := time.ParseDuration(configured)
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("%w: JWT_ACCESS_TOKEN_TTL must be a positive duration", ErrJWTConfiguration)
		}
		ttl = parsed
	}
	return NewJWTService(JWTConfig{
		Secret: []byte(secret), Issuer: issuer, Audience: audience,
		TTL: ttl, Algorithm: algorithm,
	})
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func (s *JWTService) Issue(userID string) (IssuedToken, error) {
	if strings.TrimSpace(userID) == "" {
		return IssuedToken{}, fmt.Errorf("%w: subject is required", ErrTokenClaims)
	}
	now := s.now().UTC()
	expiresAt := now.Add(s.ttl)
	claims := JWTClaims{RegisteredClaims: jwt.RegisteredClaims{
		Subject:   userID,
		Issuer:    s.issuer,
		Audience:  jwt.ClaimStrings{s.audience},
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
		ID:        uuid.NewString(),
	}}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	value, err := s.sign(token, s.secret)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("sign access token: %w", err)
	}
	return IssuedToken{Value: value, ID: claims.ID, ExpiresAt: expiresAt, ExpiresIn: s.ttl}, nil
}

func (s *JWTService) Validate(raw string) (*JWTClaims, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, ErrTokenMissing
	}
	preparsed, _, err := jwt.NewParser().ParseUnverified(raw, &JWTClaims{})
	if err != nil {
		return nil, classifyJWTError(err)
	}
	if preparsed.Method != jwt.SigningMethodHS256 || preparsed.Method.Alg() != s.algorithm {
		return nil, ErrTokenAlgorithm
	}
	claims := &JWTClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, s.signingKey,
		jwt.WithValidMethods([]string{s.algorithm}),
		jwt.WithIssuer(s.issuer),
		jwt.WithAudience(s.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(s.now),
	)
	if err != nil {
		return nil, classifyJWTError(err)
	}
	if !parsedTokenValid(token) {
		return nil, ErrTokenMalformed
	}
	if strings.TrimSpace(claims.Subject) == "" || strings.TrimSpace(claims.ID) == "" ||
		claims.IssuedAt == nil || claims.ExpiresAt == nil || claims.Issuer != s.issuer {
		return nil, ErrTokenClaims
	}
	if !claims.ExpiresAt.Time.After(s.now()) {
		return nil, ErrTokenExpired
	}
	return claims, nil
}

func (s *JWTService) signingKey(token *jwt.Token) (any, error) {
	if token.Method != jwt.SigningMethodHS256 || token.Method.Alg() != s.algorithm {
		return nil, ErrTokenAlgorithm
	}
	return s.secret, nil
}

func parsedTokenValid(token *jwt.Token) bool { return token != nil && token.Valid }

func classifyJWTError(err error) error {
	switch {
	case errors.Is(err, ErrTokenAlgorithm):
		return ErrTokenAlgorithm
	case errors.Is(err, jwt.ErrTokenExpired):
		return ErrTokenExpired
	case errors.Is(err, jwt.ErrTokenInvalidIssuer):
		return ErrTokenIssuer
	case errors.Is(err, jwt.ErrTokenInvalidAudience):
		return ErrTokenAudience
	case errors.Is(err, jwt.ErrTokenSignatureInvalid):
		return ErrTokenSignature
	case errors.Is(err, jwt.ErrTokenMalformed), errors.Is(err, jwt.ErrTokenUnverifiable):
		return ErrTokenMalformed
	default:
		return ErrTokenClaims
	}
}
