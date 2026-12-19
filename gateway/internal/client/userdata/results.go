package userdata

import (
	"context"
	"encoding/json"
	"gateway/internal/client/retry"
	"gateway/internal/errors"
	gamepb "gateway/proto/game/gen"
	pb "gateway/proto/userdata/gen"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// RecordMatchResult only accepts the server's frozen completion, never a player packet.
func (c *Client) RecordMatchResult(ctx context.Context, completed *gamepb.GameCompleted) error {
	var result struct {
		ID      string `json:"completion_id"`
		Kind    string `json:"room_type"`
		Mode    string `json:"game_mode"`
		Winner  int32  `json:"winner_team_id"`
		Players []struct {
			Account string `json:"user_id"`
			Team    int32  `json:"team_id"`
			Rank    int32  `json:"rank"`
		} `json:"players"`
	}
	if json.Unmarshal(completed.GetSettlement(), &result) != nil || result.ID != "game-completion:"+completed.GetInstanceId() || result.ID != completed.GetCompletionId() || len(result.Players) < 2 || len(result.Players) > 4 {
		return status.Error(codes.InvalidArgument, "invalid game settlement")
	}
	// Checkpoints written before room types were recorded must not award ranked points.
	if result.Kind == "" {
		result.Kind = "custom"
	}
	req := &pb.MatchResultRequest{CompletionId: result.ID, InstanceId: completed.InstanceId, RoomId: completed.RoomId, RoomType: result.Kind, GameMode: result.Mode, CompletedAtUnixMillis: completed.CompletedAtUnixMillis, WinnerTeamId: result.Winner, SettlementJson: string(completed.Settlement)}
	for _, p := range result.Players {
		req.Players = append(req.Players, &pb.MatchParticipant{AccountId: p.Account, TeamId: p.Team, Rank: p.Rank})
	}
	res, err := retry.Do(ctx, c.retryPolicy, func(ctx context.Context) (*pb.MatchResultResponse, error) {
		return c.client.RecordMatchResult(ctx, req)
	})
	if err != nil {
		return errors.MapDependencyError(err)
	}
	if res.GetCompletionId() != result.ID {
		return status.Error(codes.Internal, "mismatched result acknowledgement")
	}
	return nil
}
