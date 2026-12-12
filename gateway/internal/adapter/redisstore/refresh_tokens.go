package redisstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gateway/internal/service/auth"
	"github.com/redis/go-redis/v9"
)

var (
	createRefreshTokenScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 or redis.call('EXISTS', KEYS[2]) == 1 or redis.call('EXISTS', KEYS[3]) == 1 then
  return 0
end
if ARGV[11] ~= '' and (redis.call('EXISTS', KEYS[5]) == 1 or redis.call('EXISTS', KEYS[6]) == 1) then return 0 end
redis.call('SET', KEYS[2], 'active', 'PX', ARGV[1], 'NX')
redis.call('HSET', KEYS[1], 'account_id', ARGV[2], 'session_id', ARGV[7], 'device_id', ARGV[8], 'family_id', ARGV[3], 'created_at', ARGV[4], 'expires_at', ARGV[5], 'status', 'active')
redis.call('PEXPIRE', KEYS[1], ARGV[1])
redis.call('HSET', KEYS[3], 'account_id', ARGV[2], 'session_id', ARGV[7], 'device_id', ARGV[8], 'token_family_id', ARGV[3], 'refresh_token_hash', ARGV[9], 'created_at', ARGV[4], 'expires_at', ARGV[5], 'status', 'active')
redis.call('PEXPIRE', KEYS[3], ARGV[1])
redis.call('ZREMRANGEBYSCORE', KEYS[4], '-inf', ARGV[6])
redis.call('ZADD', KEYS[4], ARGV[5], ARGV[7])
redis.call('PEXPIRE', KEYS[4], ARGV[10])
if ARGV[11] ~= '' and tonumber(ARGV[12]) > 0 then redis.call('SET', KEYS[5], 'active', 'PX', ARGV[12]); redis.call('SET', KEYS[6], ARGV[7], 'PX', ARGV[12]) end
return 1
`)
	rotateRefreshTokenScript = redis.NewScript(`
local status = redis.call('HGET', KEYS[1], 'status')
if not status then return 0 end
local family = redis.call('HGET', KEYS[1], 'family_id')
local account = redis.call('HGET', KEYS[1], 'account_id')
local session_id = redis.call('HGET', KEYS[1], 'session_id')
if status == 'rotated' then
  local family_ttl = redis.call('PTTL', KEYS[2])
  if family_ttl > 0 then redis.call('SET', KEYS[2], 'revoked', 'PX', family_ttl) end
  if redis.call('EXISTS', KEYS[4]) == 1 then redis.call('HSET', KEYS[4], 'status', 'revoked') end
  redis.call('ZREM', KEYS[5], session_id)
  return 2
end
if status ~= 'active' or family ~= ARGV[1] or account ~= ARGV[2] or session_id ~= ARGV[3] then return 0 end
if redis.call('GET', KEYS[2]) ~= 'active' then return 0 end
if tonumber(redis.call('HGET', KEYS[1], 'expires_at') or '0') <= tonumber(ARGV[8]) then return 0 end
if redis.call('HGET', KEYS[4], 'status') ~= 'active' or redis.call('HGET', KEYS[4], 'account_id') ~= account or redis.call('HGET', KEYS[4], 'token_family_id') ~= family then return 0 end
local old_ttl = redis.call('PTTL', KEYS[1])
if old_ttl <= 0 or redis.call('EXISTS', KEYS[3]) == 1 then return 0 end
if ARGV[11] ~= '' and (redis.call('EXISTS', KEYS[6]) == 1 or redis.call('EXISTS', KEYS[7]) == 1) then return 0 end
redis.call('HSET', KEYS[1], 'status', 'rotated')
redis.call('PEXPIRE', KEYS[1], old_ttl)
redis.call('HSET', KEYS[3], 'account_id', ARGV[2], 'session_id', ARGV[3], 'device_id', ARGV[4], 'family_id', ARGV[1], 'created_at', ARGV[5], 'expires_at', ARGV[6], 'status', 'active')
redis.call('PEXPIRE', KEYS[3], ARGV[7])
redis.call('SET', KEYS[2], 'active', 'PX', ARGV[7])
redis.call('HSET', KEYS[4], 'refresh_token_hash', ARGV[9], 'expires_at', ARGV[6], 'status', 'active')
redis.call('PEXPIRE', KEYS[4], ARGV[7])
redis.call('ZREMRANGEBYSCORE', KEYS[5], '-inf', ARGV[8])
redis.call('ZADD', KEYS[5], ARGV[6], ARGV[3])
redis.call('PEXPIRE', KEYS[5], ARGV[10])
if ARGV[11] ~= '' and tonumber(ARGV[12]) > 0 then redis.call('SET', KEYS[6], 'active', 'PX', ARGV[12]); redis.call('SET', KEYS[7], ARGV[3], 'PX', ARGV[12]) end
return 1
`)
	revokeRefreshTokenScript = redis.NewScript(`
local status = redis.call('HGET', KEYS[1], 'status')
if not status then return cjson.encode({found=false}) end
local family_id = redis.call('HGET', KEYS[1], 'family_id')
local account_id = redis.call('HGET', KEYS[1], 'account_id')
local session_id = redis.call('HGET', KEYS[1], 'session_id')
local family_key = ARGV[1] .. family_id
local session_key = ARGV[2] .. session_id
local family_ttl = redis.call('PTTL', family_key)
if family_ttl > 0 then redis.call('SET', family_key, 'revoked', 'PX', family_ttl) end
if status == 'active' then redis.call('HSET', KEYS[1], 'status', 'revoked') end
if redis.call('EXISTS', session_key) == 1 then redis.call('HSET', session_key, 'status', 'revoked') end
redis.call('ZREM', 'account:' .. account_id .. ':sessions', session_id)
return cjson.encode({found=true, account_id=account_id, session_id=session_id})
`)
)

const sessionIndexTTL = 30 * 24 * time.Hour

// RefreshTokenStore persists only SHA-256 token hashes. Token-family rotation,
// replay detection and revocation are performed by Redis Lua scripts atomically.
type RefreshTokenStore struct{ client *redis.Client }

var _ auth.RefreshTokenStore = (*RefreshTokenStore)(nil)

func NewRefreshTokenStore(client *redis.Client) *RefreshTokenStore {
	return &RefreshTokenStore{client: client}
}

func (s *RefreshTokenStore) Create(ctx context.Context, record auth.RefreshTokenRecord) error {
	ttl := time.Until(record.ExpiresAt).Milliseconds()
	if ttl <= 0 {
		return auth.ErrRefreshTokenInvalid
	}
	result, err := createRefreshTokenScript.Run(ctx, s.client,
		[]string{refreshTokenKey(record.Hash), refreshFamilyKey(record.FamilyID), loginSessionKey(record.SessionID), accountSessionsKey(record.AccountID), accessJTIKey(record.SessionID, record.AccessTokenID), accessJTISessionKey(record.AccessTokenID)},
		ttl, record.AccountID, record.FamilyID, record.CreatedAt.UnixMilli(), record.ExpiresAt.UnixMilli(),
		time.Now().UnixMilli(), record.SessionID, record.DeviceID, record.Hash, sessionIndexTTL.Milliseconds(),
		record.AccessTokenID, record.AccessTokenExpiresAt.Sub(time.Now()).Milliseconds(),
	).Int()
	if err != nil {
		return fmt.Errorf("create refresh token record: %w", err)
	}
	if result != 1 {
		return errors.New("refresh token key collision")
	}
	return nil
}

func (s *RefreshTokenStore) Lookup(ctx context.Context, hash string) (auth.RefreshTokenRecord, error) {
	fields, err := s.client.HGetAll(ctx, refreshTokenKey(hash)).Result()
	if err != nil {
		return auth.RefreshTokenRecord{}, err
	}
	if len(fields) == 0 {
		return auth.RefreshTokenRecord{}, auth.ErrRefreshTokenInvalid
	}
	status := auth.RefreshTokenStatus(fields["status"])
	if fields["account_id"] == "" || fields["session_id"] == "" || fields["family_id"] == "" ||
		(status != auth.RefreshTokenActive && status != auth.RefreshTokenRotated && status != auth.RefreshTokenRevoked) {
		return auth.RefreshTokenRecord{}, errors.New("refresh token record is malformed")
	}
	created, err := strconv.ParseInt(fields["created_at"], 10, 64)
	if err != nil {
		return auth.RefreshTokenRecord{}, fmt.Errorf("parse refresh token creation time: %w", err)
	}
	expires, err := strconv.ParseInt(fields["expires_at"], 10, 64)
	if err != nil {
		return auth.RefreshTokenRecord{}, fmt.Errorf("parse refresh token expiration time: %w", err)
	}
	return auth.RefreshTokenRecord{
		Hash: hash, AccountID: fields["account_id"], SessionID: fields["session_id"], DeviceID: fields["device_id"], FamilyID: fields["family_id"],
		CreatedAt: time.UnixMilli(created).UTC(), ExpiresAt: time.UnixMilli(expires).UTC(),
		Status: status,
	}, nil
}

func (s *RefreshTokenStore) GetSession(ctx context.Context, sessionID, accountID string) (auth.LoginSession, error) {
	if s == nil || s.client == nil {
		return auth.LoginSession{}, errors.New("Redis client is not configured")
	}
	fields, err := s.client.HGetAll(ctx, loginSessionKey(sessionID)).Result()
	if err != nil {
		return auth.LoginSession{}, err
	}
	return parseLoginSession(sessionID, accountID, fields, time.Now().UTC())
}

func (s *RefreshTokenStore) HasAccessToken(ctx context.Context, sessionID, tokenID string) (bool, error) {
	if s == nil || s.client == nil || sessionID == "" || tokenID == "" {
		return false, nil
	}
	count, err := s.client.Exists(ctx, accessJTIKey(sessionID, tokenID)).Result()
	if err != nil {
		return false, err
	}
	return count == 1, nil
}

func (s *RefreshTokenStore) GetSessionByAccessToken(ctx context.Context, tokenID string) (auth.LoginSession, error) {
	if s == nil || s.client == nil || tokenID == "" {
		return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
	}
	sessionID, err := s.client.Get(ctx, accessJTISessionKey(tokenID)).Result()
	if errors.Is(err, redis.Nil) {
		return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
	}
	if err != nil {
		return auth.LoginSession{}, err
	}
	fields, err := s.client.HGetAll(ctx, loginSessionKey(sessionID)).Result()
	if err != nil {
		return auth.LoginSession{}, err
	}
	if len(fields) != 0 && fields["status"] != string(auth.RefreshTokenActive) {
		return auth.LoginSession{}, auth.ErrLoginSessionInactive
	}
	session, err := parseLoginSession(sessionID, fields["account_id"], fields, time.Now().UTC())
	if err != nil {
		return auth.LoginSession{}, err
	}
	bound, err := s.HasAccessToken(ctx, sessionID, tokenID)
	if err != nil {
		return auth.LoginSession{}, err
	}
	if !bound {
		return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
	}
	return session, nil
}

func (s *RefreshTokenStore) ListSessions(ctx context.Context, accountID string) ([]auth.LoginSession, error) {
	now := time.Now().UTC()
	index := accountSessionsKey(accountID)
	if err := s.client.ZRemRangeByScore(ctx, index, "-inf", strconv.FormatInt(now.UnixMilli(), 10)).Err(); err != nil {
		return nil, fmt.Errorf("prune expired login sessions: %w", err)
	}
	sessionIDs, err := s.client.ZRangeByScore(ctx, index, &redis.ZRangeBy{Min: strconv.FormatInt(now.UnixMilli(), 10), Max: "+inf"}).Result()
	if err != nil {
		return nil, fmt.Errorf("list account login sessions: %w", err)
	}
	sessions := make([]auth.LoginSession, 0, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		fields, getErr := s.client.HGetAll(ctx, loginSessionKey(sessionID)).Result()
		if getErr != nil {
			return nil, fmt.Errorf("read login session: %w", getErr)
		}
		session, parseErr := parseLoginSession(sessionID, accountID, fields, now)
		if errors.Is(parseErr, auth.ErrRefreshTokenInvalid) {
			_ = s.client.ZRem(ctx, index, sessionID).Err()
			continue
		}
		if parseErr != nil {
			return nil, parseErr
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}

func parseLoginSession(sessionID, accountID string, fields map[string]string, now time.Time) (auth.LoginSession, error) {
	if len(fields) == 0 || fields["account_id"] != accountID || fields["session_id"] != sessionID ||
		fields["token_family_id"] == "" || fields["refresh_token_hash"] == "" || fields["status"] != string(auth.RefreshTokenActive) {
		return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
	}
	created, err := strconv.ParseInt(fields["created_at"], 10, 64)
	if err != nil {
		return auth.LoginSession{}, fmt.Errorf("parse login session creation time: %w", err)
	}
	expires, err := strconv.ParseInt(fields["expires_at"], 10, 64)
	if err != nil {
		return auth.LoginSession{}, fmt.Errorf("parse login session expiration time: %w", err)
	}
	expiresAt := time.UnixMilli(expires).UTC()
	if !expiresAt.After(now) {
		return auth.LoginSession{}, auth.ErrRefreshTokenInvalid
	}
	return auth.LoginSession{
		SessionID: sessionID, AccountID: accountID, DeviceID: fields["device_id"],
		TokenFamilyID: fields["token_family_id"], RefreshTokenHash: fields["refresh_token_hash"],
		CreatedAt: time.UnixMilli(created).UTC(), ExpiresAt: expiresAt, Status: auth.RefreshTokenActive,
	}, nil
}

func (s *RefreshTokenStore) Rotate(ctx context.Context, oldHash string, next auth.RefreshTokenRecord, now time.Time) (auth.RefreshRotationResult, error) {
	ttl := next.ExpiresAt.Sub(now).Milliseconds()
	if ttl <= 0 {
		return auth.RefreshRotationInvalid, auth.ErrRefreshTokenInvalid
	}
	result, err := rotateRefreshTokenScript.Run(ctx, s.client,
		[]string{refreshTokenKey(oldHash), refreshFamilyKey(next.FamilyID), refreshTokenKey(next.Hash), loginSessionKey(next.SessionID), accountSessionsKey(next.AccountID), accessJTIKey(next.SessionID, next.AccessTokenID), accessJTISessionKey(next.AccessTokenID)},
		next.FamilyID, next.AccountID, next.SessionID, next.DeviceID,
		next.CreatedAt.UnixMilli(), next.ExpiresAt.UnixMilli(), ttl, now.UnixMilli(), next.Hash, sessionIndexTTL.Milliseconds(),
		next.AccessTokenID, next.AccessTokenExpiresAt.Sub(now).Milliseconds(),
	).Int()
	if err != nil {
		return auth.RefreshRotationInvalid, fmt.Errorf("atomically rotate refresh token: %w", err)
	}
	switch result {
	case 1:
		return auth.RefreshRotationSuccess, nil
	case 2:
		return auth.RefreshRotationReplay, nil
	default:
		return auth.RefreshRotationInvalid, nil
	}
}

func (s *RefreshTokenStore) Revoke(ctx context.Context, hash string, _ time.Time) (auth.RevokedLoginSession, bool, error) {
	result, err := revokeRefreshTokenScript.Run(ctx, s.client,
		[]string{refreshTokenKey(hash)}, "refresh:family:", "auth:session:").Text()
	if err != nil {
		return auth.RevokedLoginSession{}, false, fmt.Errorf("atomically revoke refresh-token family: %w", err)
	}
	var response struct {
		Found     bool   `json:"found"`
		AccountID string `json:"account_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(result), &response); err != nil {
		return auth.RevokedLoginSession{}, false, fmt.Errorf("decode refresh-token revocation result: %w", err)
	}
	return auth.RevokedLoginSession{AccountID: response.AccountID, SessionID: response.SessionID}, response.Found, nil
}

func refreshTokenKey(hash string) string         { return "refresh:token:" + hash }
func refreshFamilyKey(family string) string      { return "refresh:family:" + family }
func loginSessionKey(sessionID string) string    { return "auth:session:" + sessionID }
func accountSessionsKey(accountID string) string { return "account:" + accountID + ":sessions" }
func accessJTIKey(sessionID, tokenID string) string {
	return "auth:session:" + sessionID + ":access:" + tokenID
}
func accessJTISessionKey(tokenID string) string { return "auth:access:" + tokenID }
