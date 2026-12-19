package unittest

import (
	"context"
	"errors"
	"gateway/internal/middleware"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	internalerrors "gateway/internal/errors"
	"gateway/internal/service/auth"
	"gateway/internal/service/html/login"
	roomhandler "gateway/internal/service/html/room/room"
	"gateway/internal/service/html/room/user"
	prep "gateway/internal/service/html/room/userPreparation"
	sessionlogin "gateway/internal/service/html/sessionLogin"
	coreidempotency "gateway/internal/service/httpidempotency"
	roompb "gateway/proto/room/gen"
	userdatapb "gateway/proto/userdata/gen"
)

type httpStoreFake struct {
	generateErr    error
	ctxValue       any
	messageIDCalls int
	idemMu         sync.Mutex
	idemRecords    map[string]*coreidempotency.Record
	completeErr    error
}

func (s *httpStoreFake) GenerateMessageID(ctx context.Context) (string, error) {
	s.messageIDCalls++
	s.ctxValue = ctx.Value(contextKey{})
	if s.generateErr != nil {
		return "", s.generateErr
	}
	return "message-id", nil
}
func (s *httpStoreFake) Begin(_ context.Context, scope, key, payloadHash string, retention time.Duration) (*coreidempotency.Record, bool, error) {
	s.idemMu.Lock()
	defer s.idemMu.Unlock()
	if s.idemRecords == nil {
		s.idemRecords = map[string]*coreidempotency.Record{}
	}
	redisKey := scope + ":" + key
	if record := s.idemRecords[redisKey]; record != nil {
		copy := *record
		return &copy, false, nil
	}
	record := &coreidempotency.Record{RedisKey: redisKey, MessageID: "idem-message", PayloadHash: payloadHash, Status: coreidempotency.StatusProcessing, Retention: retention}
	s.idemRecords[redisKey] = record
	copy := *record
	return &copy, true, nil
}
func (s *httpStoreFake) Complete(_ context.Context, record *coreidempotency.Record, status int, contentType string, body []byte) (*coreidempotency.Record, error) {
	s.idemMu.Lock()
	defer s.idemMu.Unlock()
	if s.completeErr != nil {
		return nil, s.completeErr
	}
	completed := *record
	completed.Status = coreidempotency.StatusCompleted
	completed.ResponseStatus = status
	completed.ContentType = contentType
	completed.ResponseBody = append([]byte(nil), body...)
	s.idemRecords[record.RedisKey] = &completed
	return &completed, nil
}

type contextKey struct{}

func testTokenService(t *testing.T) *auth.JWTService {
	t.Helper()
	service, err := auth.NewJWTService(auth.JWTConfig{
		Secret: []byte(unitJWTSecret),
		Issuer: "gateway-test", Audience: "game-test", TTL: time.Minute,
		Algorithm: auth.SigningAlgorithmHS256,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type userDataFake struct {
	loginErr          error
	loginRejected     bool
	ctxValue          any
	loginCalls        int
	messageIDs        []string
	registrationCalls int
}

func (s *userDataFake) UserLogin(ctx context.Context, req *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	s.loginCalls++
	s.messageIDs = append(s.messageIDs, req.GetMessageId())
	s.ctxValue = ctx.Value(contextKey{})
	if s.loginErr != nil {
		return nil, s.loginErr
	}
	return &userdatapb.UserLoginResponse{MessageId: req.MessageId, Result: !s.loginRejected}, nil
}

type tokenIssuerFake struct{ err error }

func (f tokenIssuerFake) Issue(userID string) (auth.IssuedToken, error) {
	if f.err != nil {
		return auth.IssuedToken{}, f.err
	}
	return auth.IssuedToken{Value: "test-token", ExpiresAt: time.Unix(1, 0), ExpiresIn: time.Minute}, nil
}

type refreshIssuerFake struct{ err error }

func (f refreshIssuerFake) IssueSession(_ context.Context, _ string, _ string, access auth.IssuedToken) (auth.RefreshCredential, error) {
	if f.err != nil {
		return auth.RefreshCredential{}, f.err
	}
	return auth.RefreshCredential{Token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", SessionID: "login-session", ExpiresAt: time.Now().Add(auth.RefreshTokenLifetime), AccessToken: access}, nil
}
func (s *userDataFake) UserRegistration(ctx context.Context, req *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	s.registrationCalls++
	s.ctxValue = ctx.Value(contextKey{})
	return &userdatapb.UserRegistrationResponse{MessageId: req.MessageId, Result: true}, nil
}

type roomServiceFake struct {
	ctxValue    any
	createCalls int
}

func (s *roomServiceFake) record(ctx context.Context) { s.ctxValue = ctx.Value(contextKey{}) }
func (s *roomServiceFake) GetRoomInfo(ctx context.Context, _ *roompb.GetRoomInfoRequest) (*roompb.GetRoomInfoResponse, error) {
	s.record(ctx)
	return &roompb.GetRoomInfoResponse{UserIds: []string{"alice"}}, nil
}
func (s *roomServiceFake) CreateRoom(ctx context.Context, _ *roompb.CreateRoomRequest) (*roompb.CreateRoomResponse, error) {
	s.record(ctx)
	s.createCalls++
	return &roompb.CreateRoomResponse{RoomId: "room-id"}, nil
}

func TestLoginIdempotencyReplaysResponseAndRejectsPayloadReuse(t *testing.T) {
	store := &httpStoreFake{}
	users := &userDataFake{}
	handler := login.NewHandler(users, store, testTokenService(t), refreshIssuerFake{})
	request := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "login-key-1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	first := request(`{"type":"login","accountId":"alice","password":"pw"}`)
	second := request(`{"type":"login","accountId":"alice","password":"pw"}`)
	if first.Code != http.StatusOK || second.Code != first.Code || first.Body.String() == second.Body.String() {
		t.Fatalf("login should issue fresh uncached JWTs: first=(%d,%q), second=(%d,%q)", first.Code, first.Body.String(), second.Code, second.Body.String())
	}
	if users.loginCalls != 2 || store.messageIDCalls != 2 || len(users.messageIDs) != 2 {
		t.Fatalf("downstream calls=%d, Redis ID generations=%d, IDs=%v; want one reserved ID per UserData login and no response replay", users.loginCalls, store.messageIDCalls, users.messageIDs)
	}
	conflict := request(`{"type":"login","accountId":"alice","password":"different"}`)
	if conflict.Code != http.StatusOK || users.loginCalls != 3 {
		t.Fatalf("login with repeated idempotency key response=(%d,%q), UserData calls=%d; want fresh login and token", conflict.Code, conflict.Body.String(), users.loginCalls)
	}
}

func TestPreauthScopesAndAuthenticatedUserScopesAreIsolated(t *testing.T) {
	store := &httpStoreFake{}
	users := &userDataFake{}
	loginHandler := login.NewHandler(users, store, testTokenService(t), refreshIssuerFake{})
	for _, body := range []string{
		`{"type":"login","accountId":"alice","password":"pw"}`,
		`{"type":"register","accountId":"alice","password":"pw"}`,
		`{"type":"login","accountId":"bob","password":"pw"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "shared-key")
		loginHandler.ServeHTTP(httptest.NewRecorder(), req)
	}
	if users.loginCalls != 2 || users.registrationCalls != 1 || len(store.idemRecords) != 1 {
		t.Fatalf("preauth isolation calls login=%d register=%d records=%d; want 2, 1, and only registration idempotency", users.loginCalls, users.registrationCalls, len(store.idemRecords))
	}

	rooms := &roomServiceFake{}
	tokens := testTokenService(t)
	roomHandler := middleware.JWTWithLegacyBodyToken(tokens, user.NewHandler(rooms, store))
	alice, _ := tokens.Issue("alice-user")
	bob, _ := tokens.Issue("bob-user")
	call := func(token string) {
		req := httptest.NewRequest(http.MethodPost, "/room/user", strings.NewReader(`{"type":"createRoom","sessionId":"`+token+`"}`))
		req.Header.Set("Idempotency-Key", "shared-key")
		response := httptest.NewRecorder()
		roomHandler.ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Errorf("room create response=(%d,%q)", response.Code, response.Body.String())
		}
	}
	call(alice.Value)
	call(alice.Value)
	call(bob.Value)
	if rooms.createCalls != 2 {
		t.Fatalf("room create calls=%d, want one per authenticated user", rooms.createCalls)
	}
}
func (s *roomServiceFake) JoinRoom(ctx context.Context, _ *roompb.JoinRoomRequest) (*roompb.JoinRoomResponse, error) {
	s.record(ctx)
	return &roompb.JoinRoomResponse{Result: true}, nil
}
func (s *roomServiceFake) LeaveRoom(ctx context.Context, _ *roompb.LeaveRoomRequest) (*roompb.LeaveRoomResponse, error) {
	s.record(ctx)
	return &roompb.LeaveRoomResponse{Result: true}, nil
}
func (s *roomServiceFake) SetPreparation(ctx context.Context, _ *roompb.SetPreparationRequest) (*roompb.SetPreparationResponse, error) {
	s.record(ctx)
	return &roompb.SetPreparationResponse{Status: true}, nil
}
func (s *roomServiceFake) StartGame(ctx context.Context, _ *roompb.StartGameRequest) (*roompb.StartGameResponse, error) {
	s.record(ctx)
	return &roompb.StartGameResponse{Result: true}, nil
}

func requestWithMarker(handler http.Handler, body string) (*httptest.ResponseRecorder, any) {
	marker := "request-context"
	ctx := context.WithValue(context.Background(), contextKey{}, marker)
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response, marker
}

func TestLoginHandlersUseInjectedInterfacesAndPropagateContext(t *testing.T) {
	store := &httpStoreFake{}
	users := &userDataFake{}
	response, marker := requestWithMarker(login.NewHandler(users, store, testTokenService(t), refreshIssuerFake{}), `{"type":"login","accountId":"alice","password":"pw"}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"accessToken":"`) {
		t.Fatalf("login response = (%d, %q)", response.Code, response.Body.String())
	}
	if users.ctxValue != marker || store.messageIDCalls != 1 || len(users.messageIDs) != 1 || users.messageIDs[0] == "" {
		t.Fatalf("login context/RPC ID and Redis ID calls = context:%v IDs:%v redis:%d", users.ctxValue, users.messageIDs, store.messageIDCalls)
	}

	tokens := testTokenService(t)
	issued, err := tokens.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	response, marker = requestWithMarker(middleware.JWTWithLegacyBodyToken(tokens, sessionlogin.NewHandler()), `{"sessionId":"`+issued.Value+`"}`)
	if response.Code != http.StatusOK || marker == nil {
		t.Fatalf("legacy token validation response = (%d, %q), context=%v", response.Code, response.Body.String(), marker)
	}
}

func TestLoginHandlerRejectsMissingInputUnavailableAuthAndInvalidCredentials(t *testing.T) {
	for _, test := range []struct {
		name       string
		body       string
		issuer     login.TokenIssuer
		userData   *userDataFake
		wantStatus int
	}{
		{name: "missing account", body: `{"type":"login","accountId":"","password":"pw"}`, issuer: testTokenService(t), userData: &userDataFake{}, wantStatus: http.StatusBadRequest},
		{name: "missing password", body: `{"type":"login","accountId":"alice","password":""}`, issuer: testTokenService(t), userData: &userDataFake{}, wantStatus: http.StatusBadRequest},
		{name: "auth unavailable", body: `{"type":"login","accountId":"alice","password":"pw"}`, userData: &userDataFake{}, wantStatus: http.StatusServiceUnavailable},
		{name: "invalid credentials", body: `{"type":"login","accountId":"alice","password":"pw"}`, issuer: testTokenService(t), userData: &userDataFake{loginRejected: true}, wantStatus: http.StatusUnauthorized},
	} {
		t.Run(test.name, func(t *testing.T) {
			messageIDs := &httpStoreFake{}
			response, _ := requestWithMarker(login.NewHandler(test.userData, messageIDs, test.issuer), test.body)
			if response.Code != test.wantStatus {
				t.Fatalf("login response = (%d,%q), want %d", response.Code, response.Body.String(), test.wantStatus)
			}
			if (test.name == "missing account" || test.name == "missing password" || test.name == "auth unavailable") && test.userData.loginCalls != 0 {
				t.Fatalf("UserData login calls=%d, want no call", test.userData.loginCalls)
			}
		})
	}
}

func TestLoginHandlerMapsTokenSigningFailure(t *testing.T) {
	users := &userDataFake{}
	response, _ := requestWithMarker(login.NewHandler(users, &httpStoreFake{}, tokenIssuerFake{err: errors.New("signing failure")}), `{"type":"login","accountId":"alice","password":"pw"}`)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "Unable to issue access token") {
		t.Fatalf("login response = (%d,%q), want token signing failure", response.Code, response.Body.String())
	}
	if users.loginCalls != 1 {
		t.Fatalf("UserData login calls=%d, want credentials checked before signing", users.loginCalls)
	}
}

func TestLoginHandlerRejectsMissingMessageIDGenerator(t *testing.T) {
	users := &userDataFake{}
	response, _ := requestWithMarker(login.NewHandler(users, nil, testTokenService(t)), `{"type":"login","accountId":"alice","password":"pw"}`)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "Request ID service unavailable") {
		t.Fatalf("login response = (%d,%q), want request ID service unavailable", response.Code, response.Body.String())
	}
	if users.loginCalls != 0 {
		t.Fatalf("UserData login calls=%d, want no call without reserved Message ID", users.loginCalls)
	}
}

func TestLoginHandlerPreservesInfrastructureErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		store   *httpStoreFake
		users   *userDataFake
		status  int
		message string
	}{
		{name: "unexpected UserData failure", store: &httpStoreFake{}, users: &userDataFake{loginErr: errors.New("unexpected dependency failure")}, status: http.StatusInternalServerError},
		{name: "UserData unavailable", store: &httpStoreFake{}, users: &userDataFake{loginErr: internalerrors.ErrUserDataUnavailable}, status: http.StatusServiceUnavailable, message: "UserData service unavailable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, _ := requestWithMarker(login.NewHandler(test.users, test.store, testTokenService(t)), `{"type":"login","accountId":"alice","password":"pw"}`)
			if response.Code != test.status || (test.message != "" && !strings.Contains(response.Body.String(), test.message)) {
				t.Fatalf("login response = (%d, %q), want status %d containing %q", response.Code, response.Body.String(), test.status, test.message)
			}
		})
	}
}

func TestRoomHandlersUseInjectedInterfacesAndPropagateContext(t *testing.T) {
	store := &httpStoreFake{}
	rooms := &roomServiceFake{}
	tokens := testTokenService(t)
	access, err := tokens.Issue("alice")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		handler http.Handler
		body    string
	}{
		{"create room", middleware.JWTWithLegacyBodyToken(tokens, user.NewHandler(rooms, store)), `{"type":"createRoom","sessionId":"` + access.Value + `"}`},
		{"set preparation", middleware.JWTWithLegacyBodyToken(tokens, prep.NewHandler(rooms, store)), `{"type":"setPreparation","sessionId":"` + access.Value + `","roomId":"r","targetStatus":true}`},
		{"room info", middleware.JWTWithLegacyBodyToken(tokens, roomhandler.NewHandler(rooms, store)), `{"type":"getRoomInfo","sessionId":"` + access.Value + `","roomId":"r"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, marker := requestWithMarker(test.handler, test.body)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %q", response.Code, response.Body.String())
			}
			if rooms.ctxValue != marker {
				t.Fatalf("downstream context value = %v, want %v", rooms.ctxValue, marker)
			}
		})
	}
}

func TestStartRejectsUntrustedFieldsBeforeDispatch(t *testing.T) {
	tokens := testTokenService(t)
	token, err := tokens.Issue("host")
	if err != nil {
		t.Fatal(err)
	}
	handler := middleware.JWT(tokens, roomhandler.NewHandler(&roomServiceFake{}, &httpStoreFake{}))
	for _, field := range []string{`"game_mode":"squad"`, `"game_mode":null`, `"game_mode":""`, `"gameMode":"duo"`, `"user_ids":["host"]`, `"userIds":[]`, `"teams":[]`, `"userId":"host"`} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"type":"startGame","roomId":"r",`+field+`}`))
		req.Header.Set("Authorization", "Bearer "+token.Value)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s returned %d", field, response.Code)
		}
	}
}
