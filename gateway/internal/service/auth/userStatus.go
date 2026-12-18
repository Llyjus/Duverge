package auth

import (
	"context"
	"encoding/json"
	"time"

	redis "github.com/redis/go-redis/v9"
)

// Create user status and manage it after successful authentication
func UserStatusCreation(
	redisClient *redis.Client,
	ctx context.Context,
	userID string,
) error {
	statusKey := "user_status:" + userID
	status := struct {
		UserID string `json:"user_id"`
		Status string `json:"status"`
	}{
		UserID: userID,
		Status: "in_lobby",
	}
	statusJSON, err := json.Marshal(status)
	if err != nil {
		return err
	}
	return redisClient.Set(ctx, statusKey, statusJSON, 30*time.Second).Err()
}

func RenewUserStatus(
	redisClient *redis.Client,
	ctx context.Context,
	userID string,
) error {
	statusKey := "user_status:" + userID
	// Lobby status expires, but Room owns persistent membership. Never
	// shorten an in-game status below the TCP idle timeout.
	_, err := redisClient.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.ExpireXX(ctx, statusKey, 30*time.Second)
		pipe.Expire(ctx, "session_account:"+userID, 24*time.Hour)
		return nil
	})
	return err
}
