package operation

import (
	"context"
	"encoding/json"
	"github.com/redis/go-redis/v9"
	"room/internal/entity"
	"room/internal/message"
	"slices"
	"strings"
	"time"
)

// WATCH the queue before selecting candidates so concurrent searches cannot
// both miss one another. Only the first three parties of each shape can be
// needed to fill a four-seat match.
func search(ctx context.Context, tx *redis.Tx, host entity.Room, result StartResult, msg string) error {
	if !host.ValidParty() || result.RequestedMode != "" && result.RequestedMode != host.Mode {
		return ErrInvalidRoster
	}
	prefix := "search:" + host.Kind + ":" + host.Mode + ":"
	keys := []string{prefix + "1", prefix + "2", prefix + "split", prefix + "3"}
	if e := tx.Watch(ctx, keys...).Err(); e != nil {
		return e
	}
	var entries []redis.Z
	for _, key := range keys {
		values, e := tx.ZRangeWithScores(ctx, key, 0, 2).Result()
		if e != nil {
			return e
		}
		entries = append(entries, values...)
	}
	slices.SortStableFunc(entries, func(a, b redis.Z) int {
		if a.Score < b.Score {
			return -1
		}
		if a.Score > b.Score {
			return 1
		}
		return strings.Compare(a.Member.(string), b.Member.(string))
	})
	var rooms []entity.Room
	if len(entries) > 0 {
		ids := make([]string, len(entries))
		for j, v := range entries {
			ids[j] = "room:" + v.Member.(string)
		}
		if e := tx.Watch(ctx, ids...).Err(); e != nil {
			return e
		}
		values, e := tx.MGet(ctx, ids...).Result()
		if e != nil {
			return e
		}
		for j, v := range values {
			var p entity.Room
			raw, ok := v.(string)
			if !ok || json.Unmarshal([]byte(raw), &p) != nil || p.RoomID != entries[j].Member || p.Status != entity.Searching || p.Kind != host.Kind || p.Mode != host.Mode || !p.ValidParty() {
				// Another search or cancellation may have consumed this candidate
				// between reading the sorted set and watching its room.
				return redis.TxFailedErr
			}
			rooms = append(rooms, p)
		}
	}
	result.GameMode = host.Mode
	host.Invites = nil
	host.Swaps = nil
	game, ok := entity.Assemble(host, rooms)
	if !ok {
		host.Status = entity.Searching
		result.GameInstanceID = ""
		result.Searching = true
		data, e := json.Marshal(host)
		if e != nil {
			return e
		}
		response, _ := json.Marshal(result)
		_, e = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.Set(ctx, "room:"+host.RoomID, data, 0)
			p.ZAdd(ctx, host.QueueKey(), redis.Z{Score: float64(time.Now().UnixMicro()), Member: host.RoomID})
			message.QueueCompletion(ctx, p, msg, string(response))
			return nil
		})
		return e
	}
	game.GameInstanceID = result.GameInstanceID
	users, e := game.Roster()
	if e != nil {
		return ErrInvalidRoster
	}
	result.UserIDs = users
	response, _ := json.Marshal(result)
	data, e := json.Marshal(game)
	if e != nil {
		return e
	}
	_, e = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, "room:"+game.RoomID, data, 0)
		for _, party := range game.Parties[1:] {
			p.ZRem(ctx, party.QueueKey(), party.RoomID)
			party.Status = entity.Matched
			party.ActiveRoom = game.RoomID
			party.GameInstanceID = game.GameInstanceID
			raw, _ := json.Marshal(party)
			p.Set(ctx, "room:"+party.RoomID, raw, 0)
		}
		for _, u := range users {
			raw, _ := json.Marshal(entity.UserStatus{UserID: u, RoomID: game.RoomID, Status: entity.UserStatusInGame})
			p.Set(ctx, "user_status:"+u, raw, 0)
		}
		message.QueueCompletion(ctx, p, msg, string(response))
		return nil
	})
	return e
}
