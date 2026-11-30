package room

import (
	"context"
	"gateway/internal/service/html/port"
	gen "gateway/proto/room/gen"
)

func getRoomInfo(
	roomClient RoomService,
	ctx context.Context,
	roomID string) (
	[]string,
	error) {
	req := &gen.GetRoomInfoRequest{
		RoomId: roomID,
	}

	res, err := roomClient.GetRoomInfo(
		ctx,
		req,
	)

	if err != nil {
		return nil, err
	}

	return res.UserIds, nil
}

func joinRoom(
	roomClient RoomService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	roomID string,
	userId string,
) (
	bool,
	error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return false, err
	}
	req := &gen.JoinRoomRequest{
		RoomId:    roomID,
		UserId:    userId,
		MessageId: messageID,
	}

	res, err := roomClient.JoinRoom(
		ctx,
		req,
	)

	if err != nil {
		return false, err
	}

	return res.Result, nil
}

func leaveRoom(
	roomClient RoomService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	roomID string,
	userId string,
) (
	bool,
	error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return false, err
	}
	req := &gen.LeaveRoomRequest{
		RoomId:    roomID,
		UserId:    userId,
		MessageId: messageID,
	}

	res, err := roomClient.LeaveRoom(
		ctx,
		req,
	)

	if err != nil {
		return false, err
	}

	return res.Result, nil
}

func startGame(
	roomClient RoomService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	roomID string,
	userID string,
) (
	bool,
	error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return false, err
	}
	req := &gen.StartGameRequest{
		RoomId:    roomID,
		UserId:    userID,
		MessageId: messageID,
	}

	res, err := roomClient.StartGame(
		ctx,
		req,
	)

	if err != nil {
		return false, err
	}

	return res.Result, nil
}
