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
) (bool, error) {

	req := &gen.UserLoginRequest{
		MessageId: messageID,
		AccountId: accountId,
		Password:  password,
	}

	res, err := userDataClient.UserLogin(
		ctx,
		req,
	)

	if err != nil {
		return false, err
	}
	if res == nil || !res.GetResult() {
		return false, nil
	}
	return true, nil
}
