package login

import (
	"context"
	"gateway/internal/service/html/port"
	gen "gateway/proto/userdata/gen"
)

func login(
	userDataClient UserDataService,
	sessions interface {
		port.MessageIDGenerator
		port.SessionCreator
	},
	ctx context.Context,
	accountId string,
	password string) (string, error) {
	messageID, err := sessions.GenerateMessageID(ctx)
	if err != nil {
		return "", err
	}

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
	// Store the session ID in Redis
	if res.SessionId == "" {
		return "", err
	}
	sessionId, err := sessions.CreateSession(ctx, res.SessionId, accountId)
	if err != nil || sessionId == "" {
		return "", err
	}

	return sessionId, nil
}
