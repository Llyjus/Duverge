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
	mu           sync.Mutex
	records      map[string]auth.RefreshTokenRecord
	families     map[string]string
	sessions     map[string]auth.LoginSession
	accessTokens map[string]time.Time
	err          error
}

func newTestRefreshStore() *testRefreshStore {
	return &testRefreshStore{records: make(map[string]auth.RefreshTokenRecord), families: make(map[string]string), sessions: make(map[string]auth.LoginSession), accessTokens: make(map[string]time.Time)}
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
	s.sessions[record.SessionID] = auth.LoginSession{SessionID: record.SessionID, AccountID: record.AccountID, DeviceID: record.DeviceID, TokenFamilyID: record.FamilyID, RefreshTokenHash: record.Hash, CreatedAt: record.CreatedAt, ExpiresAt: record.ExpiresAt, Status: auth.RefreshTokenActive}
	if record.AccessTokenID != "" {
		s.accessTokens[record.SessionID+"\x00"+record.AccessTokenID] = record.AccessTokenExpiresAt
	}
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
func (s *testRefreshStore) GetSession(_ context.Context, sessionID, accountID string) (auth.LoginSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.LoginSession{}, s.err
	}
	session, ok := s.sessions[sessionID]
	if ok && session.AccountID == accountID && session.Status == auth.RefreshTokenActive && session.ExpiresAt.After(time.Now()) {
		return session, nil
	}
	return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
}
func (s *testRefreshStore) GetSessionByAccessToken(_ context.Context, tokenID string) (auth.LoginSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.LoginSession{}, s.err
	}
	for _, session := range s.sessions {
		if expires, ok := s.accessTokens[session.SessionID+"\x00"+tokenID]; ok && expires.After(time.Now()) && session.Status == auth.RefreshTokenActive && session.ExpiresAt.After(time.Now()) {
			return session, nil
		}
	}
	return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
}
func (s *testRefreshStore) ListSessions(_ context.Context, accountID string) ([]auth.LoginSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	result := make([]auth.LoginSession, 0, len(s.sessions))
	for _, session := range s.sessions {
		if session.AccountID == accountID && session.Status == auth.RefreshTokenActive && session.ExpiresAt.After(time.Now()) {
			result = append(result, session)
		}
	}
	return result, nil
}
func (s *testRefreshStore) HasAccessToken(_ context.Context, sessionID, tokenID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return false, s.err
	}
	expires, ok := s.accessTokens[sessionID+"\x00"+tokenID]
	return ok && expires.After(time.Now()), nil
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
	s.families[next.FamilyID] = "active"
	return auth.RefreshRotationSuccess, nil
}

func (s *testRefreshStore) Revoke(_ context.Context, hash string, now time.Time) (auth.RevokedLoginSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return auth.RevokedLoginSession{}, false, s.err
	}
	record, ok := s.records[hash]
	if !ok || !record.ExpiresAt.After(now) {
		return auth.RevokedLoginSession{}, false, nil
	}
	s.families[record.FamilyID] = "revoked"
	delete(s.sessions, record.SessionID)
	return auth.RevokedLoginSession{AccountID: record.AccountID, SessionID: record.SessionID}, true, nil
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
