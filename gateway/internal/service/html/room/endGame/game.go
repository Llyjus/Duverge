package endGame

import (
	"context"
	"gateway/internal/service/html/port"
	gen "gateway/proto/room/gen"
)

// not called by user, called by game service when game ends
func EndGame(
	roomClient RoomService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	roomID string) (
	bool,
	error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return false, err
	}
	req := &gen.EndGameRequest{
		RoomId:    roomID,
		MessageId: messageID,
	}

	res, err := roomClient.EndGame(
		ctx,
		req,
	)

	if err != nil {
		return false, err
	}

	return res.Result, nil
}
