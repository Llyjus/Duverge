package user

import (
	"context"
	gen "gateway/proto/room/gen"
)

func createRoom(
	roomClient RoomService,
	ctx context.Context,
	userId string,
	messageID string) (
	string,
	error) {
	req := &gen.CreateRoomRequest{
		UserId:    userId,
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
