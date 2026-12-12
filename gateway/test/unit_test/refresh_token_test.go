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
	mu        sync.Mutex
	records   map[string]auth.RefreshTokenRecord
	families  map[string]string
	err       error
	rotateErr error
}

func newRefreshStoreFake() *refreshStoreFake {
	return &refreshStoreFake{records: make(map[string]auth.RefreshTokenRecord), families: make(map[string]string)}
}
func (s *refreshStoreFake) Create(_ context.Context, r auth.RefreshTokenRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.records[r.Hash] = r
	s.families[r.FamilyID] = "active"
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
		return auth.RefreshRotationReplay, nil
	}
	if old.Status != auth.RefreshTokenActive || s.families[old.FamilyID] != "active" || old.AccountID != next.AccountID || old.FamilyID != next.FamilyID {
		return auth.RefreshRotationInvalid, nil
	}
	old.Status = auth.RefreshTokenRotated
	s.records[oldHash] = old
	s.records[next.Hash] = next
	return auth.RefreshRotationSuccess, nil
}
func (s *refreshStoreFake) Revoke(_ context.Context, hash string, now time.Time) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", false, s.err
	}
	r, ok := s.records[hash]
	if !ok || !r.ExpiresAt.After(now) {
		return "", false, nil
	}
	s.families[r.FamilyID] = "revoked"
	return r.AccountID, true, nil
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
	accountID, err := manager.Revoke(context.Background(), credential.Token)
	if err != nil || accountID != "alice" {
		t.Fatalf("Revoke()=(%q,%v), want validated account alice", accountID, err)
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
