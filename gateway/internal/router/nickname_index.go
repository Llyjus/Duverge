package router

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/redis/go-redis/v9"
)

const (
	nickIndex  = "profile:nick:v1:terms"
	nickCursor = "profile:nick:v1:cursor"
	nickReady  = "\x00ready"
)

// A nickname has at most 12 UTF-16 units, hence at most 78 distinct substrings.
// Equal scores give bytewise lexicographic pagination by account, including
// namesakes. The profile validator excludes the NUL separator from nicknames.
func nicknameTerms(name, account string) []redis.Z {
	if name == "" || !validProfileText(name, 12) {
		return nil
	}
	runes := []rune(strings.ToLower(name))
	terms := make(map[string]struct{})
	for i := range runes {
		for j := i + 1; j <= len(runes); j++ {
			terms[string(runes[i:j])] = struct{}{}
		}
	}
	entries := make([]redis.Z, 0, len(terms))
	for term := range terms {
		entries = append(entries, redis.Z{Member: term + "\x00" + account})
	}
	return entries
}

func storedTerms(raw, account string) []redis.Z {
	var bio publicBio
	if json.Unmarshal([]byte(raw), &bio) != nil {
		return nil
	}
	return nicknameTerms(bio.Nickname, account)
}

func saveProfile(ctx context.Context, db *redis.Client, account string, writes map[string]any, nickname string) error {
	if nickname == "" {
		return db.MSet(ctx, writes).Err()
	}
	key := bioPrefix + account
	entries := nicknameTerms(nickname, account)
	for attempt := 0; ; attempt++ {
		err := db.Watch(ctx, func(tx *redis.Tx) error {
			old, err := tx.Get(ctx, key).Result()
			if err != nil && err != redis.Nil {
				return err
			}
			var remove []any
			for _, item := range storedTerms(old, account) {
				remove = append(remove, item.Member)
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				if len(remove) > 0 {
					pipe.ZRem(ctx, nickIndex, remove...)
				}
				pipe.ZAdd(ctx, nickIndex, entries...)
				pipe.MSet(ctx, writes)
				return nil
			})
			return err
		}, key)
		if err != redis.TxFailedErr || attempt >= 4 {
			return err
		}
	}
}

// Bootstrap older bios once, committing one SCAN page and its checkpoint
// together. A timed-out request leaves a resumable cursor. WATCH prevents
// stale page data from reintroducing a nickname changed during backfill.
// Delete nickIndex and nickCursor together to force a fresh rebuild.
func ensureNicknameIndex(ctx context.Context, db *redis.Client) error {
	for {
		if _, err := db.ZScore(ctx, nickIndex, nickReady).Result(); err != redis.Nil {
			return err
		}
		err := db.Watch(ctx, func(tx *redis.Tx) error {
			cursor, err := tx.Get(ctx, nickCursor).Uint64()
			if err != nil && err != redis.Nil {
				return err
			}
			if cursor == 0 {
				if _, err := tx.ZScore(ctx, nickIndex, nickReady).Result(); err != redis.Nil {
					return err
				}
			}
			keys, next, err := tx.Scan(ctx, cursor, bioPrefix+"*", 64).Result()
			if err != nil {
				return err
			}
			var entries []redis.Z
			if len(keys) > 0 {
				if err = tx.Watch(ctx, keys...).Err(); err != nil {
					return err
				}
				values, err := tx.MGet(ctx, keys...).Result()
				if err != nil {
					return err
				}
				for i, key := range keys {
					raw, _ := values[i].(string)
					entries = append(entries, storedTerms(raw, strings.TrimPrefix(key, bioPrefix))...)
				}
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				if next == 0 {
					entries = append(entries, redis.Z{Member: nickReady})
					pipe.Del(ctx, nickCursor)
				} else {
					pipe.Set(ctx, nickCursor, next, 0)
				}
				if len(entries) > 0 {
					pipe.ZAdd(ctx, nickIndex, entries...)
				}
				return nil
			})
			return err
		}, nickCursor)
		if err != nil && err != redis.TxFailedErr {
			return err
		}
	}
}

func searchAccounts(ctx context.Context, db *redis.Client, query string, offset, limit int64) ([]string, error) {
	query = strings.TrimSpace(query)
	if query == "" || !validProfileText(query, 12) || offset < 0 || limit <= 0 {
		return []string{}, nil
	}
	if err := ensureNicknameIndex(ctx, db); err != nil {
		return nil, err
	}
	prefix := strings.ToLower(query) + "\x00"
	members, err := db.ZRangeByLex(ctx, nickIndex, &redis.ZRangeBy{
		Min: "[" + prefix, Max: "(" + prefix + "\xff", Offset: offset, Count: limit,
	}).Result()
	if err != nil {
		return nil, err
	}
	for i, s := range members {
		members[i] = strings.TrimPrefix(s, prefix)
	}
	return members, nil
}

// Account for the exact ID hit if it was already skipped by the lex range.
func nicknameOffset(ctx context.Context, db *redis.Client, query, account string, offset int64) (int64, error) {
	if err := ensureNicknameIndex(ctx, db); err != nil {
		return 0, err
	}
	prefix := strings.ToLower(query) + "\x00"
	member := prefix + account
	if _, err := db.ZScore(ctx, nickIndex, member).Result(); err == redis.Nil {
		return offset, nil
	} else if err != nil {
		return 0, err
	}
	before, err := db.ZLexCount(ctx, nickIndex, "["+prefix, "("+member).Result()
	if err != nil {
		return 0, err
	}
	if before < offset {
		offset++
	}
	return offset, nil
}
