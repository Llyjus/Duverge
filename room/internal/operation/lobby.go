package operation

import (
	"context"
	"encoding/json"
	"github.com/redis/go-redis/v9"
	"room/internal/entity"
	"room/internal/message"
)

// The lobby and idempotent reply commit under the same WATCH as membership.
func EditLobby(ctx context.Context, c *redis.Client, id string, edit func(*entity.Room) error, ids ...string) error {
	key := "room:" + id
	msg := messageKeyFromIDs(ids)
	keys := []string{key}
	if msg != "" {
		keys = append(keys, msg, message.LeaseKey(msg))
	}
	for range 5 {
		err := c.Watch(ctx, func(tx *redis.Tx) error {
			if e := message.EnsureProcessing(ctx, tx, msg, message.OwnerTokenFromIDs(ids)); e != nil {
				return e
			}
			raw, e := tx.Get(ctx, key).Bytes()
			if e != nil {
				return e
			}
			var room entity.Room
			if e = json.Unmarshal(raw, &room); e != nil {
				return e
			}
			previous := append([]string(nil), room.Invites...)
			searching := room.Status == entity.Searching
			if e = edit(&room); e != nil {
				return e
			}
			raw, e = json.Marshal(room)
			if e != nil {
				return e
			}
			_, e = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
				if searching {
					p.ZRem(ctx, room.QueueKey(), room.RoomID)
				}
				for _, target := range previous {
					if !containsID(room.Invites, target) {
						p.Del(ctx, "invite:v1:"+id+":"+target)
					}
				}
				p.Set(ctx, key, raw, 0)
				message.QueueCompletion(ctx, p, msg, "true")
				return nil
			})
			return e
		}, keys...)
		if err != redis.TxFailedErr {
			return err
		}
	}
	return redis.TxFailedErr
}
