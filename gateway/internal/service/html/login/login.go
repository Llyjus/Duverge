package login

import (
	"context"
	gen "gateway/proto/userdata/gen"
)

func login(
	userDataClient UserDataService,
	ctx context.Context,
	accountId string,
	password string,
	messageID string,
) (string, error) {

	req := &gen.UserLoginRequest{
		MessageId: messageID,
		AccountId: accountId,
		Password:  password,
	}

	res, err := userDataClient.UserLogin(
		ctx,
		req,
	)

	if err != nil || res == nil {
		return "", err
	}
	if res.SessionId == "" {
		return "", err
	}
	return res.SessionId, nil
}
