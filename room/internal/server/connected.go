package server

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"room/internal/entity"
	pb "room/proto/gen"
	"slices"
	"time"
)

// UserConnected atomically fences old disconnects and restores membership.
// Watching both keys also serializes reconnect with EndGame and host transfer.
func (s *RoomServer) UserConnected(ctx context.Context, req *pb.UserConnectedRequest) (*pb.UserConnectedResponse, error) {
	user, id := req.GetUserId(), req.GetConnectionId()
	if user == "" || id == "" {
		return nil, status.Error(codes.InvalidArgument, "missing user or connection")
	}
	key, owner := "user_status:"+user, "session_account:"+user
	for attempt := 0; attempt < 5; attempt++ {
		out := new(pb.UserConnectedResponse)
		err := s.client.Watch(ctx, func(tx *redis.Tx) error {
			var previous entity.UserStatus
			raw, err := tx.Get(ctx, key).Bytes()
			if err != nil && err != redis.Nil {
				return err
			}
			if err == nil {
				if err = json.Unmarshal(raw, &previous); err != nil {
					return err
				}
			}
			next := entity.UserStatus{UserID: user, Status: entity.UserStatusInLobby}
			ttl := 30 * time.Second
			var updated []byte
			roomKey := "room:" + previous.RoomID
			if previous.RoomID != "" {
				if err := tx.Watch(ctx, roomKey).Err(); err != nil {
					return err
				}
				raw, err := tx.Get(ctx, roomKey).Bytes()
				if err != nil && err != redis.Nil {
					return err
				}
				if err == nil {
					var room entity.Room
					if err = json.Unmarshal(raw, &room); err != nil {
						return err
					}
					if slices.Contains(room.UserIDs, user) {
						out.RoomId = previous.RoomID
						next.RoomID = previous.RoomID
						next.Status = entity.UserStatusInRoom
						ttl = 0
						if room.Status == entity.RoomStatusInGame {
							next.Status = entity.UserStatusInGame
							out.GameInstanceId = room.GameInstanceID
						}
						if slices.Contains(room.DisconnectedUserIDs, user) {
							room.DisconnectedUserIDs = slices.DeleteFunc(room.DisconnectedUserIDs, func(v string) bool { return v == user })
							updated, err = json.Marshal(room)
							if err != nil {
								return err
							}
						}
					}
				}
			}
			data, err := json.Marshal(next)
			if err != nil {
				return err
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Set(ctx, owner, "session:"+id, 24*time.Hour)
				pipe.Set(ctx, key, data, ttl)
				if updated != nil {
					pipe.Set(ctx, roomKey, updated, 0)
				}
				return nil
			})
			return err
		}, key, owner)
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, redis.TxFailedErr) {
			return nil, status.Errorf(codes.Unavailable, "connection registration: %v", err)
		}
	}
	return nil, status.Error(codes.Aborted, "concurrent membership change")
}
