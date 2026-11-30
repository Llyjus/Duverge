package login

import (
	"context"
	"gateway/internal/service/html/port"
	gen "gateway/proto/userdata/gen"
)

func register(
	userDataClient UserDataService,
	sessions port.MessageIDGenerator,
	ctx context.Context,
	username,
	password string) (bool, error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return false, err
	}

	req := &gen.UserRegistrationRequest{
		MessageId: messageID,
		AccountId: username,
		Password:  password,
	}

	res, err := userDataClient.UserRegistration(
		ctx,
		req,
	)

	if err != nil || res == nil {
		return false, err
	}

	return res.Result, nil
}
