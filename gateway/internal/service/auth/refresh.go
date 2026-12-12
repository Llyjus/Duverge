package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const RefreshTokenLifetime = 7 * 24 * time.Hour

var (
	ErrRefreshTokenInvalid  = errors.New("refresh token is invalid")
	ErrRefreshTokenReplay   = errors.New("refresh token replay detected")
	ErrRefreshTokenStore    = errors.New("refresh token store failure")
	ErrLoginSessionInactive = errors.New("login session is inactive")
)

type RefreshTokenStatus string

const (
	RefreshTokenActive  RefreshTokenStatus = "active"
	RefreshTokenRotated RefreshTokenStatus = "rotated"
	RefreshTokenRevoked RefreshTokenStatus = "revoked"
)

type RefreshTokenRecord struct {
	Hash                 string
	AccountID            string
	SessionID            string
	DeviceID             string
	FamilyID             string
	AccessTokenID        string
	AccessTokenExpiresAt time.Time
	CreatedAt            time.Time
	ExpiresAt            time.Time
	Status               RefreshTokenStatus
}

type LoginSession struct {
	SessionID        string
	AccountID        string
	DeviceID         string
	TokenFamilyID    string
	RefreshTokenHash string
	CreatedAt        time.Time
	ExpiresAt        time.Time
	Status           RefreshTokenStatus
}

type RevokedLoginSession struct {
	AccountID string
	SessionID string
}

type RefreshRotationResult int

const (
	RefreshRotationInvalid RefreshRotationResult = iota
	RefreshRotationSuccess
	RefreshRotationReplay
)

// RefreshTokenStore provides atomic token-family operations. Rotate must allow
// only one successful consumer and revoke the family when a rotated token is reused.
type RefreshTokenStore interface {
	Create(context.Context, RefreshTokenRecord) error
	Lookup(context.Context, string) (RefreshTokenRecord, error)
	GetSession(context.Context, string, string) (LoginSession, error)
	GetSessionByAccessToken(context.Context, string) (LoginSession, error)
	HasAccessToken(context.Context, string, string) (bool, error)
	ListSessions(context.Context, string) ([]LoginSession, error)
	Rotate(context.Context, string, RefreshTokenRecord, time.Time) (RefreshRotationResult, error)
	Revoke(context.Context, string, time.Time) (RevokedLoginSession, bool, error)
}

type AccessTokenIssuer interface {
	Issue(userID string) (IssuedToken, error)
}

type RefreshCredential struct {
	Token       string
	SessionID   string
	ExpiresAt   time.Time
	AccessToken IssuedToken
}

type CredentialPair struct {
	AccessToken  IssuedToken
	RefreshToken RefreshCredential
	SessionID    string
}

type RefreshTokenManager struct {
	store  RefreshTokenStore
	access AccessTokenIssuer
	now    func() time.Time
	random func([]byte) (int, error)
	ttl    time.Duration
}

func NewRefreshTokenManager(store RefreshTokenStore, access AccessTokenIssuer) (*RefreshTokenManager, error) {
	if store == nil || access == nil {
		return nil, fmt.Errorf("refresh token store and access token issuer are required")
	}
	return &RefreshTokenManager{store: store, access: access, now: func() time.Time { return time.Now().UTC() }, random: rand.Read, ttl: RefreshTokenLifetime}, nil
}

func HashRefreshToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (m *RefreshTokenManager) Issue(ctx context.Context, accountID string, deviceIDs ...string) (RefreshCredential, error) {
	deviceID := ""
	if len(deviceIDs) > 0 {
		deviceID = deviceIDs[0]
	}
	access, err := m.access.Issue(accountID)
	if err != nil {
		return RefreshCredential{}, err
	}
	return m.IssueSession(ctx, accountID, deviceID, access)
}

func (m *RefreshTokenManager) IssueSession(ctx context.Context, accountID, deviceID string, access IssuedToken) (RefreshCredential, error) {
	if strings.TrimSpace(accountID) == "" {
		return RefreshCredential{}, fmt.Errorf("account ID is required")
	}
	credential, err := m.newCredential()
	if err != nil {
		return RefreshCredential{}, err
	}
	now := m.now().UTC()
	deviceID = strings.TrimSpace(deviceID)
	if len(deviceID) > 128 {
		return RefreshCredential{}, fmt.Errorf("device ID must be at most 128 bytes")
	}
	sessionID := uuid.NewString()
	record := RefreshTokenRecord{
		Hash: HashRefreshToken(credential.Token), AccountID: accountID, SessionID: sessionID,
		DeviceID: deviceID, FamilyID: uuid.NewString(),
		AccessTokenID: access.ID, AccessTokenExpiresAt: access.ExpiresAt,
		CreatedAt: now, ExpiresAt: now.Add(m.ttl), Status: RefreshTokenActive,
	}
	if err := m.store.Create(ctx, record); err != nil {
		return RefreshCredential{}, fmt.Errorf("%w: create refresh token: %v", ErrRefreshTokenStore, err)
	}
	credential.SessionID = sessionID
	credential.ExpiresAt = record.ExpiresAt
	credential.AccessToken = access
	return credential, nil
}

func (m *RefreshTokenManager) Rotate(ctx context.Context, raw string) (CredentialPair, error) {
	if !validRefreshTokenShape(raw) {
		return CredentialPair{}, ErrRefreshTokenInvalid
	}
	oldHash := HashRefreshToken(raw)
	old, err := m.store.Lookup(ctx, oldHash)
	if err != nil {
		if errors.Is(err, ErrRefreshTokenInvalid) {
			return CredentialPair{}, ErrRefreshTokenInvalid
		}
		return CredentialPair{}, fmt.Errorf("%w: lookup refresh token: %v", ErrRefreshTokenStore, err)
	}
	newCredential, err := m.newCredential()
	if err != nil {
		return CredentialPair{}, err
	}
	now := m.now().UTC()
	access, err := m.access.Issue(old.AccountID)
	if err != nil {
		return CredentialPair{}, fmt.Errorf("issue access token: %w", err)
	}
	next := RefreshTokenRecord{
		Hash: HashRefreshToken(newCredential.Token), AccountID: old.AccountID, SessionID: old.SessionID,
		DeviceID: old.DeviceID, FamilyID: old.FamilyID,
		AccessTokenID: access.ID, AccessTokenExpiresAt: access.ExpiresAt,
		CreatedAt: now, ExpiresAt: now.Add(m.ttl), Status: RefreshTokenActive,
	}
	result, err := m.store.Rotate(ctx, oldHash, next, now)
	if err != nil {
		return CredentialPair{}, fmt.Errorf("%w: rotate refresh token: %v", ErrRefreshTokenStore, err)
	}
	switch result {
	case RefreshRotationReplay:
		return CredentialPair{}, ErrRefreshTokenReplay
	case RefreshRotationSuccess:
		// Continue to issue access credentials only after the atomic rotation wins.
	default:
		return CredentialPair{}, ErrRefreshTokenInvalid
	}
	newCredential.ExpiresAt = next.ExpiresAt
	newCredential.SessionID = old.SessionID
	newCredential.AccessToken = access
	return CredentialPair{AccessToken: access, RefreshToken: newCredential, SessionID: old.SessionID}, nil
}

func (m *RefreshTokenManager) ResolveLoginSession(ctx context.Context, accountID, sessionID string) (LoginSession, error) {
	session, err := m.store.GetSession(ctx, sessionID, accountID)
	if err != nil {
		if errors.Is(err, ErrRefreshTokenInvalid) {
			return LoginSession{}, ErrRefreshTokenInvalid
		}
		return LoginSession{}, fmt.Errorf("%w: look up login session: %v", ErrRefreshTokenStore, err)
	}
	return session, nil
}

func (m *RefreshTokenManager) ListSessions(ctx context.Context, accountID string) ([]LoginSession, error) {
	return m.store.ListSessions(ctx, accountID)
}

// Revoke invalidates the refresh-token family and returns its server-validated
// account ID when the token was known. Callers must not use client-supplied IDs.
func (m *RefreshTokenManager) Revoke(ctx context.Context, raw string) (RevokedLoginSession, error) {
	if !validRefreshTokenShape(raw) {
		return RevokedLoginSession{}, nil
	}
	session, _, err := m.store.Revoke(ctx, HashRefreshToken(raw), m.now().UTC())
	if err != nil {
		return RevokedLoginSession{}, fmt.Errorf("%w: revoke refresh token: %v", ErrRefreshTokenStore, err)
	}
	return session, nil
}

func (m *RefreshTokenManager) newCredential() (RefreshCredential, error) {
	bytes := make([]byte, 32)
	if _, err := m.random(bytes); err != nil {
		return RefreshCredential{}, fmt.Errorf("generate refresh token: %w", err)
	}
	return RefreshCredential{Token: base64.RawURLEncoding.EncodeToString(bytes)}, nil
}

func validRefreshTokenShape(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(decoded) == 32
}
