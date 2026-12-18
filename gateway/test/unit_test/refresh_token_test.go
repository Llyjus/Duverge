package unittest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gateway/internal/service/auth"
)

type refreshStoreFake struct {
	mu           sync.Mutex
	records      map[string]auth.RefreshTokenRecord
	families     map[string]string
	sessions     map[string]auth.LoginSession
	accessTokens map[string]time.Time
	err          error
	rotateErr    error
}

func newRefreshStoreFake() *refreshStoreFake {
	return &refreshStoreFake{records: make(map[string]auth.RefreshTokenRecord), families: make(map[string]string), sessions: make(map[string]auth.LoginSession), accessTokens: make(map[string]time.Time)}
}
func (s *refreshStoreFake) Create(_ context.Context, r auth.RefreshTokenRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.records[r.Hash] = r
	s.families[r.FamilyID] = "active"
	s.sessions[r.SessionID] = auth.LoginSession{SessionID: r.SessionID, AccountID: r.AccountID, DeviceID: r.DeviceID, TokenFamilyID: r.FamilyID, RefreshTokenHash: r.Hash, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, Status: auth.RefreshTokenActive}
	if r.AccessTokenID != "" {
		s.accessTokens[r.SessionID+"\x00"+r.AccessTokenID] = r.AccessTokenExpiresAt
	}
	return nil
}
func (s *refreshStoreFake) Lookup(_ context.Context, hash string) (auth.RefreshTokenRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.RefreshTokenRecord{}, s.err
	}
	r, ok := s.records[hash]
	if !ok || !r.ExpiresAt.After(time.Now()) {
		return auth.RefreshTokenRecord{}, auth.ErrRefreshTokenInvalid
	}
	return r, nil
}
func (s *refreshStoreFake) GetSession(_ context.Context, sessionID, accountID string) (auth.LoginSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[sessionID]
	if ok && session.AccountID == accountID && session.Status == auth.RefreshTokenActive && session.ExpiresAt.After(time.Now()) {
		return session, nil
	}
	return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
}
func (s *refreshStoreFake) GetSessionByAccessToken(_ context.Context, tokenID string) (auth.LoginSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range s.sessions {
		if expires, ok := s.accessTokens[session.SessionID+"\x00"+tokenID]; ok && expires.After(time.Now()) && session.Status == auth.RefreshTokenActive {
			return session, nil
		}
	}
	return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
}
func (s *refreshStoreFake) ListSessions(_ context.Context, accountID string) ([]auth.LoginSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]auth.LoginSession, 0, len(s.sessions))
	for _, session := range s.sessions {
		if session.AccountID != accountID || session.Status != auth.RefreshTokenActive || !session.ExpiresAt.After(time.Now()) {
			continue
		}
		result = append(result, session)
	}
	return result, nil
}
func (s *refreshStoreFake) HasAccessToken(_ context.Context, sessionID, tokenID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	expires, ok := s.accessTokens[sessionID+"\x00"+tokenID]
	return ok && expires.After(time.Now()), nil
}
func (s *refreshStoreFake) Rotate(_ context.Context, oldHash string, next auth.RefreshTokenRecord, now time.Time) (auth.RefreshRotationResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.RefreshRotationInvalid, s.err
	}
	if s.rotateErr != nil {
		return auth.RefreshRotationInvalid, s.rotateErr
	}
	old, ok := s.records[oldHash]
	if !ok || !old.ExpiresAt.After(now) {
		return auth.RefreshRotationInvalid, nil
	}
	if old.Status == auth.RefreshTokenRotated {
		s.families[old.FamilyID] = "revoked"
		delete(s.sessions, old.SessionID)
		return auth.RefreshRotationReplay, nil
	}
	if old.Status != auth.RefreshTokenActive || s.families[old.FamilyID] != "active" || old.AccountID != next.AccountID || old.FamilyID != next.FamilyID {
		return auth.RefreshRotationInvalid, nil
	}
	old.Status = auth.RefreshTokenRotated
	s.records[oldHash] = old
	s.records[next.Hash] = next
	session := s.sessions[next.SessionID]
	session.RefreshTokenHash = next.Hash
	session.ExpiresAt = next.ExpiresAt
	s.sessions[next.SessionID] = session
	if next.AccessTokenID != "" {
		s.accessTokens[next.SessionID+"\x00"+next.AccessTokenID] = next.AccessTokenExpiresAt
	}
	return auth.RefreshRotationSuccess, nil
}
func (s *refreshStoreFake) Revoke(_ context.Context, hash string, now time.Time) (auth.RevokedLoginSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.RevokedLoginSession{}, false, s.err
	}
	r, ok := s.records[hash]
	if !ok || !r.ExpiresAt.After(now) {
		return auth.RevokedLoginSession{}, false, nil
	}
	s.families[r.FamilyID] = "revoked"
	delete(s.sessions, r.SessionID)
	return auth.RevokedLoginSession{AccountID: r.AccountID, SessionID: r.SessionID}, true, nil
}

func TestRefreshTokenGenerationHashAndSevenDayLifetime(t *testing.T) {
	store := newRefreshStoreFake()
	manager, err := auth.NewRefreshTokenManager(store, testTokenService(t))
	if err != nil {
		t.Fatal(err)
	}
	first, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if first.Token == second.Token || len(first.Token) != 43 {
		t.Fatalf("refresh tokens should be distinct 256-bit opaque values")
	}
	sum := sha256.Sum256([]byte(first.Token))
	firstHash := hex.EncodeToString(sum[:])
	if firstHash != auth.HashRefreshToken(first.Token) {
		t.Fatal("HashRefreshToken does not return SHA-256 hex digest")
	}
	record, ok := store.records[firstHash]
	if !ok || record.AccountID != "alice" || record.Status != auth.RefreshTokenActive || !record.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatalf("stored refresh record = %+v, exists=%v", record, ok)
	}
	if got := first.ExpiresAt.Sub(record.CreatedAt); got < auth.RefreshTokenLifetime-time.Second || got > auth.RefreshTokenLifetime+time.Second {
		t.Fatalf("refresh token lifetime = %s, want 7 days", got)
	}
}

func TestRefreshManagerRejectsMissingDependenciesAndEmptyAccount(t *testing.T) {
	issuer := testTokenService(t)
	if _, err := auth.NewRefreshTokenManager(nil, issuer); err == nil {
		t.Fatal("constructor accepted a nil Store")
	}
	if _, err := auth.NewRefreshTokenManager(newRefreshStoreFake(), nil); err == nil {
		t.Fatal("constructor accepted a nil access-token issuer")
	}
	manager, _ := auth.NewRefreshTokenManager(newRefreshStoreFake(), issuer)
	if _, err := manager.Issue(context.Background(), " "); err == nil {
		t.Fatal("Issue() accepted an empty account ID")
	}
}

func TestRefreshRotationReplayRevokesFamilyAndIssuesValidPair(t *testing.T) {
	store := newRefreshStoreFake()
	access := testTokenService(t)
	manager, err := auth.NewRefreshTokenManager(store, access)
	if err != nil {
		t.Fatal(err)
	}
	old, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := manager.Rotate(context.Background(), old.Token)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := access.Validate(pair.AccessToken.Value)
	if err != nil || claims.Subject != "alice" {
		t.Fatalf("rotated access claims=(%+v,%v), want subject alice", claims, err)
	}
	if got := pair.RefreshToken.ExpiresAt.Sub(time.Now()); got < auth.RefreshTokenLifetime-time.Second || got > auth.RefreshTokenLifetime+time.Second {
		t.Fatalf("rotated refresh lifetime = %s, want 7 days", got)
	}
	if _, err := manager.Rotate(context.Background(), old.Token); !errors.Is(err, auth.ErrRefreshTokenReplay) {
		t.Fatalf("reusing rotated token error = %v, want replay error", err)
	}
	if _, err := manager.Rotate(context.Background(), pair.RefreshToken.Token); !errors.Is(err, auth.ErrRefreshTokenInvalid) {
		t.Fatalf("family token after replay error = %v, want invalid", err)
	}
}

func TestRefreshTokenRejectsUnknownExpiredMalformedAndRevoked(t *testing.T) {
	store := newRefreshStoreFake()
	manager, _ := auth.NewRefreshTokenManager(store, testTokenService(t))
	if _, err := manager.Rotate(context.Background(), strings.Repeat("A", 43)); !errors.Is(err, auth.ErrRefreshTokenInvalid) {
		t.Fatalf("unknown token error = %v", err)
	}
	credential, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Revoke(context.Background(), credential.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Rotate(context.Background(), credential.Token); !errors.Is(err, auth.ErrRefreshTokenInvalid) {
		t.Fatalf("revoked token error = %v", err)
	}
	expired, err := manager.Issue(context.Background(), "bob")
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	record := store.records[auth.HashRefreshToken(expired.Token)]
	record.ExpiresAt = time.Now().Add(-time.Second)
	store.records[record.Hash] = record
	store.mu.Unlock()
	if _, err := manager.Rotate(context.Background(), expired.Token); !errors.Is(err, auth.ErrRefreshTokenInvalid) {
		t.Fatalf("expired token error = %v", err)
	}
	if _, err := manager.Rotate(context.Background(), "bad"); !errors.Is(err, auth.ErrRefreshTokenInvalid) {
		t.Fatalf("malformed token error = %v", err)
	}
}

func TestConcurrentRefreshRotationHasAtMostOneSuccess(t *testing.T) {
	store := newRefreshStoreFake()
	manager, _ := auth.NewRefreshTokenManager(store, testTokenService(t))
	credential, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	const attempts = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	wg.Add(attempts)
	for range attempts {
		go func() {
			defer wg.Done()
			if _, err := manager.Rotate(context.Background(), credential.Token); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful concurrent rotations = %d, want exactly 1", successes)
	}
}

func TestRefreshStoreFailuresAreReportedAndLogoutReturnsValidatedIdentity(t *testing.T) {
	store := newRefreshStoreFake()
	manager, _ := auth.NewRefreshTokenManager(store, testTokenService(t))
	store.err = errors.New("redis unavailable")
	if _, err := manager.Issue(context.Background(), "alice"); !errors.Is(err, auth.ErrRefreshTokenStore) {
		t.Fatalf("store failure error = %v, want ErrRefreshTokenStore", err)
	}
	store.err = nil
	credential, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	revoked, err := manager.Revoke(context.Background(), credential.Token)
	if err != nil || revoked.AccountID != "alice" || revoked.SessionID != credential.SessionID {
		t.Fatalf("Revoke()=(%+v,%v), want validated account/session", revoked, err)
	}
	store.err = errors.New("redis unavailable")
	if _, err := manager.Rotate(context.Background(), credential.Token); !errors.Is(err, auth.ErrRefreshTokenStore) {
		t.Fatalf("rotation store failure = %v, want ErrRefreshTokenStore", err)
	}
	if _, err := manager.Revoke(context.Background(), credential.Token); !errors.Is(err, auth.ErrRefreshTokenStore) {
		t.Fatalf("revocation store failure = %v, want ErrRefreshTokenStore", err)
	}
	store.err = nil
	store.rotateErr = errors.New("atomic rotate unavailable")
	if _, err := manager.Rotate(context.Background(), credential.Token); !errors.Is(err, auth.ErrRefreshTokenStore) {
		t.Fatalf("atomic rotation failure = %v, want ErrRefreshTokenStore", err)
	}
}

type failingAccessIssuer struct{ err error }

func (f failingAccessIssuer) Issue(string) (auth.IssuedToken, error) {
	return auth.IssuedToken{}, f.err
}

func TestRefreshRotationDoesNotConsumeTokenWhenAccessIssuanceFails(t *testing.T) {
	store := newRefreshStoreFake()
	manager, _ := auth.NewRefreshTokenManager(store, testTokenService(t))
	credential, err := manager.Issue(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	managerWithBrokenIssuer, _ := auth.NewRefreshTokenManager(store, failingAccessIssuer{err: errors.New("signing failed")})
	if _, err := managerWithBrokenIssuer.Rotate(context.Background(), credential.Token); err == nil {
		t.Fatal("Rotate() succeeded despite access-token issuance failure")
	}
	if _, err := manager.Rotate(context.Background(), credential.Token); err != nil {
		t.Fatalf("token was consumed before Access Token issuance: %v", err)
	}
}

func TestDeviceLoginSessionsRotateAndRevokeIndependently(t *testing.T) {
	ctx := context.Background()
	store := newRefreshStoreFake()
	manager, _ := auth.NewRefreshTokenManager(store, testTokenService(t))
	deviceA, err := manager.Issue(ctx, "shared-account", "device-a")
	if err != nil {
		t.Fatal(err)
	}
	deviceB, err := manager.Issue(ctx, "shared-account", "device-b")
	if err != nil {
		t.Fatal(err)
	}
	if deviceA.SessionID == deviceB.SessionID || deviceA.SessionID == "" || deviceB.SessionID == "" {
		t.Fatalf("login session IDs are not independent: A=%q B=%q", deviceA.SessionID, deviceB.SessionID)
	}
	sessions, err := manager.ListSessions(ctx, "shared-account")
	if err != nil || len(sessions) != 2 {
		t.Fatalf("ListSessions() returned %d sessions, err=%v; want both devices", len(sessions), err)
	}
	loginA, err := manager.ResolveLoginSession(ctx, "shared-account", deviceA.SessionID)
	if err != nil || loginA.DeviceID != "device-a" {
		t.Fatalf("ResolveLoginSession(A)=(%+v,%v)", loginA, err)
	}
	loginB, err := manager.ResolveLoginSession(ctx, "shared-account", deviceB.SessionID)
	if err != nil || loginB.DeviceID != "device-b" || loginA.TokenFamilyID == loginB.TokenFamilyID {
		t.Fatalf("independent session metadata A=%+v B=%+v err=%v", loginA, loginB, err)
	}

	rotatedA, err := manager.Rotate(ctx, deviceA.Token)
	if err != nil || rotatedA.SessionID != deviceA.SessionID || rotatedA.RefreshToken.SessionID != deviceA.SessionID {
		t.Fatalf("Device A rotation did not preserve its session: pair=%+v err=%v", rotatedA, err)
	}
	rotatedB, err := manager.Rotate(ctx, deviceB.Token)
	if err != nil {
		t.Fatalf("Device A rotation invalidated Device B: %v", err)
	}
	if revoked, err := manager.Revoke(ctx, rotatedA.RefreshToken.Token); err != nil || revoked.AccountID != "shared-account" || revoked.SessionID != deviceA.SessionID {
		t.Fatalf("revoke Device A=(%+v,%v)", revoked, err)
	}
	if _, err := manager.ResolveLoginSession(ctx, "shared-account", deviceA.SessionID); !errors.Is(err, auth.ErrRefreshTokenInvalid) {
		t.Fatalf("revoked Device A session error=%v, want invalid", err)
	}
	if _, err := manager.ResolveLoginSession(ctx, "shared-account", deviceB.SessionID); err != nil {
		t.Fatalf("revoking Device A invalidated Device B session: %v", err)
	}
	if _, err := manager.Rotate(ctx, rotatedB.RefreshToken.Token); err != nil {
		t.Fatalf("Device B could not refresh after Device A logout: %v", err)
	}
	remaining, err := manager.ListSessions(ctx, "shared-account")
	if err != nil || len(remaining) != 1 || remaining[0].SessionID != deviceB.SessionID {
		t.Fatalf("remaining sessions=%+v err=%v, want only Device B", remaining, err)
	}
}
