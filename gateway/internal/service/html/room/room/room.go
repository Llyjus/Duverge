package room

import (
	"context"
	gen "gateway/proto/room/gen"
)

func getRoomInfo(
	roomClient RoomService,
	ctx context.Context,
	roomID string) (
	*gen.GetRoomInfoResponse,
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

	return res, nil
}

func joinRoom(
	roomClient RoomService,
	ctx context.Context,
	roomID string,
	userId string,
	messageID string, teamID int32, inviter string,
) (
	bool,
	error) {
	req := &gen.JoinRoomRequest{InviterId: inviter, TeamId: teamID,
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
	ctx context.Context,
	roomID string,
	userId string,
	messageID string,
) (
	bool,
	error) {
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
	ctx context.Context,
	roomID string,
	userID string,
	messageID, mode string,
) (*gen.StartGameResponse, error) {
	req := &gen.StartGameRequest{GameMode: mode,
		RoomId:    roomID,
		UserId:    userID,
		MessageId: messageID,
	}

	res, err := roomClient.StartGame(
		ctx,
		req,
	)

	if err != nil {
		return nil, err
	}

	return res, nil
}
