package user

import (
	"context"
	gen "gateway/proto/room/gen"
)

type createOptions struct {
	RoomType string `json:"room_type,omitempty"`
	GameMode string `json:"game_mode,omitempty"`
	TeamID   int32  `json:"team_id,omitempty"`
}

func createRoom(
	roomClient RoomService,
	ctx context.Context,
	userId string,
	messageID string, options createOptions) (
	string,
	error) {
	req := &gen.CreateRoomRequest{
		UserId: userId, RoomType: options.RoomType, GameMode: options.GameMode, TeamId: options.TeamID,
		MessageId: messageID,
	}

	res, err := roomClient.CreateRoom(
		ctx,
		req,
	)

	if err != nil {
		return "", err
	}

	return res.RoomId, nil
}
