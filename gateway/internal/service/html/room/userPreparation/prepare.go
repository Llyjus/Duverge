package userpreparation

import (
	"context"
	gen "gateway/proto/room/gen"
)

func setPreparation(
	roomClient RoomService,
	ctx context.Context,
	roomID string,
	userId string,
	targetStatus bool,
	messageID string) (
	bool,
	error) {
	req := &gen.SetPreparationRequest{
		RoomId:       roomID,
		UserId:       userId,
		TargetStatus: targetStatus,
		MessageId:    messageID,
	}

	res, err := roomClient.SetPreparation(
		ctx,
		req,
	)

	if err != nil {
		return false, err
	}

	return res.Status, nil
}
