package integrationtest

import (
	"context"
	"strings"
	"testing"

	userdataclient "gateway/internal/client/userdata"
	userdatapb "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
)

type mismatchedMessageIDUserData struct {
	userdatapb.UnimplementedUserDataServiceServer
}

func (mismatchedMessageIDUserData) UserLogin(context.Context, *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	return &userdatapb.UserLoginResponse{MessageId: "different-id", Result: true}, nil
}

func (mismatchedMessageIDUserData) UserRegistration(context.Context, *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	return &userdatapb.UserRegistrationResponse{MessageId: "different-id", Result: true}, nil
}

func TestUserDataClientValidatesRequiredMessageIDs(t *testing.T) {
	addr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	client, err := userdataclient.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	for _, test := range []struct {
		name string
		call func() error
	}{
		{name: "nil login request", call: func() error { _, err := client.UserLogin(context.Background(), nil); return err }},
		{name: "empty login message ID", call: func() error {
			_, err := client.UserLogin(context.Background(), &userdatapb.UserLoginRequest{})
			return err
		}},
		{name: "nil registration request", call: func() error {
			_, err := client.UserRegistration(context.Background(), nil)
			return err
		}},
		{name: "empty registration message ID", call: func() error {
			_, err := client.UserRegistration(context.Background(), &userdatapb.UserRegistrationRequest{})
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.call()
			if err == nil || !strings.Contains(err.Error(), "message_id is required") {
				t.Fatalf("call error = %v, want required message_id error", err)
			}
		})
	}
}

func TestUserDataClientRejectsMismatchedResponseMessageIDs(t *testing.T) {
	addr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, mismatchedMessageIDUserData{})
	})
	client, err := userdataclient.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	ctx := context.Background()
	if response, err := client.UserLogin(ctx, &userdatapb.UserLoginRequest{MessageId: "login-id"}); err == nil || response != nil {
		t.Fatalf("UserLogin() = (%v, %v), want mismatch error and nil response", response, err)
	}
	if response, err := client.UserRegistration(ctx, &userdatapb.UserRegistrationRequest{MessageId: "register-id"}); err == nil || response != nil {
		t.Fatalf("UserRegistration() = (%v, %v), want mismatch error and nil response", response, err)
	}
}

func TestUserDataClientAcceptsMatchingResponseMessageIDs(t *testing.T) {
	addr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	client, err := userdataclient.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	loginResponse, err := client.UserLogin(context.Background(), &userdatapb.UserLoginRequest{
		MessageId: "login-id",
		AccountId: "account",
		Password:  "password",
	})
	if err != nil || loginResponse.GetMessageId() != "login-id" {
		t.Fatalf("UserLogin() = (%v, %v), want matching response", loginResponse, err)
	}
	registrationResponse, err := client.UserRegistration(context.Background(), &userdatapb.UserRegistrationRequest{
		MessageId: "register-id",
		AccountId: "account",
		Password:  "password",
	})
	if err != nil || registrationResponse.GetMessageId() != "register-id" {
		t.Fatalf("UserRegistration() = (%v, %v), want matching response", registrationResponse, err)
	}
}
