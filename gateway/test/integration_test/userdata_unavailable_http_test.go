package integrationtest

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/adapter/redisstore"
	userdataclient "gateway/internal/client/userdata"
	loginhandler "gateway/internal/service/html/login"
	userdatapb "gateway/proto/userdata/gen"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type unavailableHTTPUserData struct {
	userdatapb.UnimplementedUserDataServiceServer
}

func (unavailableHTTPUserData) UserRegistration(context.Context, *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	return nil, status.Error(codes.Unavailable, "injected service outage")
}

func (unavailableHTTPUserData) UserLogin(context.Context, *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	return nil, status.Error(codes.Unavailable, "injected service outage")
}

func TestLoginAndRegistrationReportUserDataUnavailable(t *testing.T) {
	redisAddr := startTestRedis(t)
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, unavailableHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)

	redisClient := newTestRedisClient(redisAddr)
	t.Cleanup(func() { _ = redisClient.Close() })
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient))

	for _, operation := range []string{"register", "login"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			body := `{"type":"` + operation + `","accountId":"probe","password":"probe"}`
			request := httptest.NewRequest("POST", "/login", strings.NewReader(body)).WithContext(ctx)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != 503 {
				t.Fatalf("HTTP status = %d, want 503; body: %s", response.Code, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), "UserData service unavailable") {
				t.Fatalf("unexpected response body: %s", response.Body.String())
			}
		})
	}
}

type successfulHTTPUserData struct {
	userdatapb.UnimplementedUserDataServiceServer
}

func (successfulHTTPUserData) UserRegistration(_ context.Context, request *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	if request.GetMessageId() == "" || request.GetAccountId() != "account" || request.GetPassword() != "password" {
		return nil, status.Error(codes.InvalidArgument, "unexpected registration request")
	}
	return &userdatapb.UserRegistrationResponse{MessageId: request.GetMessageId(), Result: true}, nil
}

func (successfulHTTPUserData) UserLogin(_ context.Context, request *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	if request.GetMessageId() == "" || request.GetAccountId() != "account" || request.GetPassword() != "password" {
		return nil, status.Error(codes.InvalidArgument, "unexpected login request")
	}
	return &userdatapb.UserLoginResponse{
		MessageId: request.GetMessageId(),
		Result:    true,
		SessionId: "session-123",
	}, nil
}

func TestLoginHandlerSuccessAndClientErrors(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)

	redisClient := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = redisClient.Close() })
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient))

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "registration success", body: `{"type":"register","accountId":"account","password":"password"}`, wantStatus: 200, wantBody: `"success":true`},
		{name: "login success", body: `{"type":"login","accountId":"account","password":"password"}`, wantStatus: 200, wantBody: `"sessionId":"session-123"`},
		{name: "unknown operation", body: `{"type":"delete"}`, wantStatus: 400, wantBody: "Invalid request type"},
		{name: "malformed JSON", body: `{"type":`, wantStatus: 400, wantBody: "Invalid request body"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/login", strings.NewReader(test.body))
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("HTTP status = %d, want %d; body: %s", response.Code, test.wantStatus, response.Body.String())
			}
			if !strings.Contains(response.Body.String(), test.wantBody) {
				t.Fatalf("response body %q does not contain %q", response.Body.String(), test.wantBody)
			}
		})
	}
}

func TestLoginOperationMapsRedisFailureToServiceUnavailable(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)

	redisClient := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		MaxRetries:   -1,
		DialTimeout:  100 * time.Millisecond,
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
	})
	t.Cleanup(func() { _ = redisClient.Close() })

	request := httptest.NewRequest("POST", "/login", strings.NewReader(`{"type":"register","accountId":"account","password":"password"}`))
	response := httptest.NewRecorder()
	loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient)).ServeHTTP(response, request)

	if response.Code != 503 || !strings.Contains(response.Body.String(), "Redis service unavailable") {
		t.Fatalf("response = (%d, %q), want 503 with Redis service unavailable", response.Code, response.Body.String())
	}
}

func TestLoginHandlerRejectsDuplicateRegistrationAndInvalidCredentials(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, &rejectedHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)

	redisClient := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = redisClient.Close() })
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient))

	for _, test := range []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "duplicate registration", body: `{"type":"register","accountId":"account","password":"password"}`, wantStatus: 401, wantBody: "Account already exists"},
		{name: "invalid credentials", body: `{"type":"login","accountId":"account","password":"wrong"}`, wantStatus: 401, wantBody: "Invalid username or password"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("POST", "/login", strings.NewReader(test.body)))
			if response.Code != test.wantStatus || !strings.Contains(response.Body.String(), test.wantBody) {
				t.Fatalf("response = (%d, %q), want (%d, %q)", response.Code, response.Body.String(), test.wantStatus, test.wantBody)
			}
		})
	}
}

type rejectedHTTPUserData struct {
	userdatapb.UnimplementedUserDataServiceServer
}

func (*rejectedHTTPUserData) UserRegistration(_ context.Context, request *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	return &userdatapb.UserRegistrationResponse{MessageId: request.GetMessageId(), Result: false}, nil
}

func (*rejectedHTTPUserData) UserLogin(_ context.Context, request *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	return &userdatapb.UserLoginResponse{MessageId: request.GetMessageId(), Result: false}, nil
}

type internalErrorHTTPUserData struct {
	userdatapb.UnimplementedUserDataServiceServer
}

func (internalErrorHTTPUserData) UserRegistration(context.Context, *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	return nil, status.Error(codes.Internal, "injected internal failure")
}

func (internalErrorHTTPUserData) UserLogin(context.Context, *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	return nil, status.Error(codes.Internal, "injected internal failure")
}

func TestLoginHandlerReportsRequestTimeout(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, delayedUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)

	redisClient := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = redisClient.Close() })
	for _, operation := range []string{"login", "register"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			body := `{"type":"` + operation + `","accountId":"account","password":"password"}`
			request := httptest.NewRequest("POST", "/login", strings.NewReader(body)).WithContext(ctx)
			response := httptest.NewRecorder()

			loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient)).ServeHTTP(response, request)

			if response.Code != 503 || !strings.Contains(response.Body.String(), "Request timed out") {
				t.Fatalf("response = (%d, %q), want 503 Request timed out", response.Code, response.Body.String())
			}
		})
	}
}

func TestLoginHandlerMapsRedisFailureToServiceUnavailable(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)

	redisClient := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:1",
		MaxRetries:   -1,
		DialTimeout:  100 * time.Millisecond,
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
	})
	t.Cleanup(func() { _ = redisClient.Close() })

	request := httptest.NewRequest("POST", "/login", strings.NewReader(`{"type":"login","accountId":"account","password":"password"}`))
	response := httptest.NewRecorder()
	loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient)).ServeHTTP(response, request)

	if response.Code != 503 || !strings.Contains(response.Body.String(), "Redis service unavailable") {
		t.Fatalf("response = (%d, %q), want 503 with Redis service unavailable", response.Code, response.Body.String())
	}
}

func TestLoginHandlerMapsUnexpectedUserDataErrorsToInternalServerError(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, internalErrorHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)
	redisClient := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = redisClient.Close() })
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient))

	for _, test := range []struct {
		operation string
		wantBody  string
	}{
		{operation: "login", wantBody: "Error occurred while logging in"},
		{operation: "register", wantBody: "Error occurred while registering"},
	} {
		t.Run(test.operation, func(t *testing.T) {
			body := `{"type":"` + test.operation + `","accountId":"account","password":"password"}`
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("POST", "/login", strings.NewReader(body)))
			if response.Code != 500 || !strings.Contains(response.Body.String(), test.wantBody) {
				t.Fatalf("response = (%d, %q), want 500 %q", response.Code, response.Body.String(), test.wantBody)
			}
		})
	}
}

func TestSuccessfulLoginResponseIsValidJSON(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)
	redisClient := newTestRedisClient(startTestRedis(t))
	t.Cleanup(func() { _ = redisClient.Close() })
	response := httptest.NewRecorder()

	loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient)).ServeHTTP(
		response,
		httptest.NewRequest("POST", "/login", strings.NewReader(`{"type":"login","accountId":"account","password":"password"}`)),
	)

	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if body["success"] != true || body["sessionId"] != "session-123" {
		t.Fatalf("unexpected login response: %#v", body)
	}
}
