package integrationtest

import (
	"context"
	"errors"
	"sync"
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

type testRefreshStore struct {
	mu       sync.Mutex
	records  map[string]auth.RefreshTokenRecord
	families map[string]string
	err      error
}

func newTestRefreshStore() *testRefreshStore {
	return &testRefreshStore{records: make(map[string]auth.RefreshTokenRecord), families: make(map[string]string)}
}

func (s *testRefreshStore) Create(_ context.Context, record auth.RefreshTokenRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if _, ok := s.records[record.Hash]; ok {
		return errors.New("duplicate token hash")
	}
	s.records[record.Hash] = record
	s.families[record.FamilyID] = "active"
	return nil
}

func (s *testRefreshStore) Lookup(_ context.Context, hash string) (auth.RefreshTokenRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.RefreshTokenRecord{}, s.err
	}
	record, ok := s.records[hash]
	if !ok || !record.ExpiresAt.After(time.Now()) {
		return auth.RefreshTokenRecord{}, auth.ErrRefreshTokenInvalid
	}
	return record, nil
}

func (s *testRefreshStore) Rotate(_ context.Context, oldHash string, next auth.RefreshTokenRecord, now time.Time) (auth.RefreshRotationResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.RefreshRotationInvalid, s.err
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
	s.families[next.FamilyID] = "active"
	return auth.RefreshRotationSuccess, nil
}

func (s *testRefreshStore) Revoke(_ context.Context, hash string, now time.Time) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", false, s.err
	}
	record, ok := s.records[hash]
	if !ok || !record.ExpiresAt.After(now) {
		return "", false, nil
	}
	s.families[record.FamilyID] = "revoked"
	return record.AccountID, true, nil
}

func testRefreshManager(t *testing.T, access *auth.JWTService) (*auth.RefreshTokenManager, *testRefreshStore) {
	t.Helper()
	store := newTestRefreshStore()
	manager, err := auth.NewRefreshTokenManager(store, access)
	if err != nil {
		t.Fatal(err)
	}
	return manager, store
}
