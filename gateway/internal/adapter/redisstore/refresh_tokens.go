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
if redis.call('EXISTS', KEYS[1]) == 1 or redis.call('EXISTS', KEYS[2]) == 1 then
  return 0
end
redis.call('SET', KEYS[2], 'active', 'PX', ARGV[1], 'NX')
redis.call('HSET', KEYS[1], 'account_id', ARGV[2], 'family_id', ARGV[3], 'created_at', ARGV[4], 'expires_at', ARGV[5], 'status', 'active')
redis.call('PEXPIRE', KEYS[1], ARGV[1])
return 1
`)
	rotateRefreshTokenScript = redis.NewScript(`
local status = redis.call('HGET', KEYS[1], 'status')
if not status then return 0 end
local family = redis.call('HGET', KEYS[1], 'family_id')
local account = redis.call('HGET', KEYS[1], 'account_id')
if status == 'rotated' then
  local family_ttl = redis.call('PTTL', KEYS[2])
  if family_ttl > 0 then redis.call('SET', KEYS[2], 'revoked', 'PX', family_ttl) end
  return 2
end
if status ~= 'active' or family ~= ARGV[1] or account ~= ARGV[2] then return 0 end
if redis.call('GET', KEYS[2]) ~= 'active' then return 0 end
if tonumber(redis.call('HGET', KEYS[1], 'expires_at') or '0') <= tonumber(ARGV[8]) then return 0 end
local old_ttl = redis.call('PTTL', KEYS[1])
if old_ttl <= 0 then return 0 end
redis.call('HSET', KEYS[1], 'status', 'rotated')
redis.call('PEXPIRE', KEYS[1], old_ttl)
redis.call('HSET', KEYS[3], 'account_id', ARGV[3], 'family_id', ARGV[4], 'created_at', ARGV[5], 'expires_at', ARGV[6], 'status', 'active')
redis.call('PEXPIRE', KEYS[3], ARGV[7])
redis.call('SET', KEYS[2], 'active', 'PX', ARGV[7])
return 1
`)
	revokeRefreshTokenScript = redis.NewScript(`
local status = redis.call('HGET', KEYS[1], 'status')
if not status then return cjson.encode({found=false}) end
local family_id = redis.call('HGET', KEYS[1], 'family_id')
local account_id = redis.call('HGET', KEYS[1], 'account_id')
local family_key = ARGV[1] .. family_id
local family_ttl = redis.call('PTTL', family_key)
if family_ttl > 0 then redis.call('SET', family_key, 'revoked', 'PX', family_ttl) end
if status == 'active' then redis.call('HSET', KEYS[1], 'status', 'revoked') end
return cjson.encode({found=true, account_id=account_id})
`)
)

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
		[]string{refreshTokenKey(record.Hash), refreshFamilyKey(record.FamilyID)},
		ttl, record.AccountID, record.FamilyID, record.CreatedAt.UnixMilli(), record.ExpiresAt.UnixMilli(),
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
	if fields["account_id"] == "" || fields["family_id"] == "" ||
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
		Hash: hash, AccountID: fields["account_id"], FamilyID: fields["family_id"],
		CreatedAt: time.UnixMilli(created).UTC(), ExpiresAt: time.UnixMilli(expires).UTC(),
		Status: status,
	}, nil
}

func (s *RefreshTokenStore) Rotate(ctx context.Context, oldHash string, next auth.RefreshTokenRecord, now time.Time) (auth.RefreshRotationResult, error) {
	ttl := next.ExpiresAt.Sub(now).Milliseconds()
	if ttl <= 0 {
		return auth.RefreshRotationInvalid, auth.ErrRefreshTokenInvalid
	}
	result, err := rotateRefreshTokenScript.Run(ctx, s.client,
		[]string{refreshTokenKey(oldHash), refreshFamilyKey(next.FamilyID), refreshTokenKey(next.Hash)},
		next.FamilyID, next.AccountID, next.AccountID, next.FamilyID,
		next.CreatedAt.UnixMilli(), next.ExpiresAt.UnixMilli(), ttl, now.UnixMilli(),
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

func (s *RefreshTokenStore) Revoke(ctx context.Context, hash string, _ time.Time) (string, bool, error) {
	result, err := revokeRefreshTokenScript.Run(ctx, s.client,
		[]string{refreshTokenKey(hash)}, "refresh:family:").Text()
	if err != nil {
		return "", false, fmt.Errorf("atomically revoke refresh-token family: %w", err)
	}
	var response struct {
		Found     bool   `json:"found"`
		AccountID string `json:"account_id"`
	}
	if err := json.Unmarshal([]byte(result), &response); err != nil {
		return "", false, fmt.Errorf("decode refresh-token revocation result: %w", err)
	}
	return response.AccountID, response.Found, nil
}

func refreshTokenKey(hash string) string    { return "refresh:token:" + hash }
func refreshFamilyKey(family string) string { return "refresh:family:" + family }
