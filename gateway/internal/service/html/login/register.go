package login

import (
	"context"
	gen "gateway/proto/userdata/gen"
)

func register(
	userDataClient UserDataService,
	ctx context.Context,
	username,
	password string,
	messageID string,
) (bool, error) {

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
