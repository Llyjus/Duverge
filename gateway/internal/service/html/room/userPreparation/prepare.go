package userpreparation

import (
	"context"
	"gateway/internal/service/html/port"
	gen "gateway/proto/room/gen"
)

func setPreparation(
	roomClient RoomService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	roomID string,
	userId string,
	targetStatus bool) (
	bool,
	error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return false, err
	}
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
