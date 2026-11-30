package user

import (
	"context"
	"gateway/internal/service/html/port"
	gen "gateway/proto/room/gen"
)

func createRoom(
	roomClient RoomService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	userId string) (
	string,
	error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return "", err
	}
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
