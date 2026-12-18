package integrationtest

import (
	"context"
	"encoding/json"
	"gateway/internal/middleware"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/adapter/redisstore"
	userdataclient "gateway/internal/client/userdata"
	"gateway/internal/service/auth"
	loginhandler "gateway/internal/service/html/login"
	userdatapb "gateway/proto/userdata/gen"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type unavailableHTTPUserData struct {
	code codes.Code
	userdatapb.UnimplementedUserDataServiceServer
}

func (u unavailableHTTPUserData) UserRegistration(context.Context, *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	return nil, status.Error(u.code, "injected service outage")
}

func (u unavailableHTTPUserData) UserLogin(context.Context, *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	return nil, status.Error(u.code, "injected service outage")
}

func TestLoginAndRegistrationReportUserDataUnavailable(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			redisAddr := startTestRedis(t)
			userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
				userdatapb.RegisterUserDataServiceServer(server, unavailableHTTPUserData{code: code})
			})
			userDataClient, err := userdataclient.NewClient(userDataAddr)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(userDataClient.Close)

			redisClient := newTestRedisClient(redisAddr)
			t.Cleanup(func() { _ = redisClient.Close() })
			tokens := testJWTService(t)
			refreshTokens, _ := testRefreshManager(t, tokens)
			handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), tokens, refreshTokens)

			for _, operation := range []string{"register", "login"} {
				t.Run(operation, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					body := `{"type":"` + operation + `","accountId":"probe","password":"probe"}`
					request := httptest.NewRequest("POST", "/login", strings.NewReader(body)).WithContext(ctx)
					response := httptest.NewRecorder()

					handler.ServeHTTP(response, request)

					if response.Code != 503 || response.Header().Get("Retry-After") != "1" {
						t.Fatalf("HTTP status = %d, want 503; body: %s", response.Code, response.Body.String())
					}
					if !strings.Contains(response.Body.String(), "UserData service unavailable") {
						t.Fatalf("unexpected response body: %s", response.Body.String())
					}
				})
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
	tokens := testJWTService(t)
	refreshTokens, _ := testRefreshManager(t, tokens)
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), tokens, refreshTokens)

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "registration success", body: `{"type":"register","accountId":"account","password":"password"}`, wantStatus: 200, wantBody: `"success":true`},
		{name: "login success", body: `{"type":"login","accountId":"account","password":"password"}`, wantStatus: 200, wantBody: `"accessToken":"`},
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

func TestRegistrationOperationMapsRedisFailureToServiceUnavailable(t *testing.T) {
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
	loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), testJWTService(t)).ServeHTTP(response, request)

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
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), testJWTService(t))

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

			loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), testJWTService(t)).ServeHTTP(response, request)

			if response.Code != 503 || !strings.Contains(response.Body.String(), "Request timed out") {
				t.Fatalf("response = (%d, %q), want 503 Request timed out", response.Code, response.Body.String())
			}
		})
	}
}

func TestJWTValidationSucceedsWithoutRedis(t *testing.T) {
	tokens := testJWTService(t)
	issued, err := tokens.Issue("account")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := tokens.Validate(issued.Value)
	if err != nil || claims.Subject != "account" {
		t.Fatalf("token claims = (%+v, %v), want sub=account", claims, err)
	}

	// The validator and middleware have no Redis dependency. This protected
	// handler authenticates a token without a Redis client or Session lookup.
	protected := middleware.JWT(tokens, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := middleware.UserIDFromContext(r.Context())
		if !ok || userID != "account" {
			t.Errorf("authenticated context user = (%q, %v), want account", userID, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	protectedRequest := httptest.NewRequest(http.MethodPost, "/protected", strings.NewReader(`{"userId":"attacker"}`))
	protectedRequest.Header.Set("Authorization", "Bearer "+issued.Value)
	protectedResponse := httptest.NewRecorder()
	protected.ServeHTTP(protectedResponse, protectedRequest)
	if protectedResponse.Code != http.StatusNoContent {
		t.Fatalf("protected response = %d %q, want 204", protectedResponse.Code, protectedResponse.Body.String())
	}
}

func TestLoginDoesNotIssueJWTWhenUserDataMessageIDCannotBeReserved(t *testing.T) {
	userDataAddr := startGRPCServer(t, func(server *grpc.Server) {
		userdatapb.RegisterUserDataServiceServer(server, successfulHTTPUserData{})
	})
	userDataClient, err := userdataclient.NewClient(userDataAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(userDataClient.Close)
	redisClient := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", MaxRetries: -1,
		DialTimeout: 20 * time.Millisecond, ReadTimeout: 20 * time.Millisecond, WriteTimeout: 20 * time.Millisecond,
	})
	t.Cleanup(func() { _ = redisClient.Close() })
	response := httptest.NewRecorder()
	loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), testJWTService(t)).ServeHTTP(
		response,
		httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"type":"login","accountId":"account","password":"password"}`)),
	)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "Redis service unavailable") || strings.Contains(response.Body.String(), "accessToken") {
		t.Fatalf("login response=(%d,%q), want 503 with no token before UserData call", response.Code, response.Body.String())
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
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), testJWTService(t))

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

	tokens := testJWTService(t)
	refreshTokens, refreshStore := testRefreshManager(t, tokens)
	loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), tokens, refreshTokens).ServeHTTP(
		response,
		httptest.NewRequest("POST", "/login", strings.NewReader(`{"type":"login","accountId":"account","password":"password"}`)),
	)

	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if body["success"] != true || body["accessToken"] == "" || body["refreshToken"] == "" || body["sessionId"] != body["accessToken"] || body["loginSessionId"] == "" || body["loginSessionId"] == body["sessionId"] || body["tokenType"] != "Bearer" {
		t.Fatalf("unexpected login response: %#v", body)
	}
	refreshValue := body["refreshToken"].(string)
	record, ok := refreshStore.records[auth.HashRefreshToken(refreshValue)]
	if !ok || record.AccountID != "account" || record.Hash == refreshValue {
		t.Fatalf("login refresh token record=%+v exists=%v; want hash-only account record", record, ok)
	}
	claims, err := tokens.Validate(body["accessToken"].(string))
	if err != nil || claims.Subject != "account" {
		t.Fatalf("token claims = (%+v, %v), want subject account", claims, err)
	}
}

func TestDifferentDeviceLoginsCreateIndependentRefreshSessions(t *testing.T) {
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
	tokens := testJWTService(t)
	refreshTokens, _ := testRefreshManager(t, tokens)
	handler := loginhandler.NewHandler(userDataClient, redisstore.NewHTTPStore(redisClient), tokens, refreshTokens)
	loginDevice := func(deviceID string) map[string]any {
		t.Helper()
		body := `{"type":"login","accountId":"account","password":"password","deviceId":"` + deviceID + `"}`
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body)))
		if response.Code != http.StatusOK {
			t.Fatalf("login %s status=%d body=%s", deviceID, response.Code, response.Body.String())
		}
		var responseBody map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &responseBody); err != nil {
			t.Fatal(err)
		}
		return responseBody
	}
	deviceA := loginDevice("device-a")
	deviceB := loginDevice("device-b")
	if deviceA["loginSessionId"] == "" || deviceB["loginSessionId"] == "" || deviceA["loginSessionId"] == deviceB["loginSessionId"] {
		t.Fatalf("login session IDs must be unique per device: A=%v B=%v", deviceA["loginSessionId"], deviceB["loginSessionId"])
	}
	pairA, err := refreshTokens.Rotate(context.Background(), deviceA["refreshToken"].(string))
	if err != nil || pairA.SessionID != deviceA["loginSessionId"] {
		t.Fatalf("device A refresh pair=%+v err=%v", pairA, err)
	}
	pairB, err := refreshTokens.Rotate(context.Background(), deviceB["refreshToken"].(string))
	if err != nil || pairB.SessionID != deviceB["loginSessionId"] {
		t.Fatalf("device B refresh pair=%+v err=%v", pairB, err)
	}
	revoked, err := refreshTokens.Revoke(context.Background(), pairA.RefreshToken.Token)
	if err != nil || revoked.SessionID != deviceA["loginSessionId"] {
		t.Fatalf("device A logout=(%+v,%v)", revoked, err)
	}
	if _, err := refreshTokens.Rotate(context.Background(), pairB.RefreshToken.Token); err != nil {
		t.Fatalf("logging out device A invalidated device B: %v", err)
	}
}
