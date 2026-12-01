package unittest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	internalerrors "gateway/internal/errors"
	"gateway/internal/service/html/login"
	endgame "gateway/internal/service/html/room/endGame"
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
	authID         string
	userID         string
	createdID      string
	createCalls    int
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
func (s *httpStoreFake) CreateSession(ctx context.Context, sessionID, accountID string) (string, error) {
	s.createCalls++
	s.ctxValue = ctx.Value(contextKey{})
	s.createdID = sessionID + ":" + accountID
	return sessionID, nil
}
func (s *httpStoreFake) AuthenticateSession(ctx context.Context, _ string) (string, error) {
	s.ctxValue = ctx.Value(contextKey{})
	return s.authID, nil
}
func (s *httpStoreFake) GetUserIDFromSessionID(ctx context.Context, _ string) (string, error) {
	s.ctxValue = ctx.Value(contextKey{})
	return s.userID, nil
}

type contextKey struct{}

type userDataFake struct {
	loginErr          error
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
	return &userdatapb.UserLoginResponse{MessageId: req.MessageId, Result: true, SessionId: "sid"}, nil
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
	handler := login.NewHandler(users, store)
	request := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "login-key-1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	first := request(`{"type":"login","accountId":"alice","password":"pw"}`)
	second := request(`{"type":"login","accountId":"alice","password":"pw"}`)
	if first.Code != http.StatusOK || second.Code != first.Code || second.Body.String() != first.Body.String() {
		t.Fatalf("login responses differ: first=(%d,%q), second=(%d,%q)", first.Code, first.Body.String(), second.Code, second.Body.String())
	}
	if users.loginCalls != 1 || store.messageIDCalls != 0 || len(users.messageIDs) != 1 || store.createCalls != 2 {
		t.Fatalf("downstream calls=%d, standalone MessageID generations=%d, session writes=%d, IDs=%v; want one downstream call, two session writes and an atomically reserved ID", users.loginCalls, store.messageIDCalls, store.createCalls, users.messageIDs)
	}
	conflict := request(`{"type":"login","accountId":"alice","password":"different"}`)
	if conflict.Code != http.StatusConflict || users.loginCalls != 1 {
		t.Fatalf("payload reuse response=(%d,%q), UserData calls=%d; want 409 and one call", conflict.Code, conflict.Body.String(), users.loginCalls)
	}
}

func TestPreauthScopesAndAuthenticatedUserScopesAreIsolated(t *testing.T) {
	store := &httpStoreFake{}
	users := &userDataFake{}
	loginHandler := login.NewHandler(users, store)
	for _, body := range []string{
		`{"type":"login","accountId":"alice","password":"pw"}`,
		`{"type":"register","accountId":"alice","password":"pw"}`,
		`{"type":"login","accountId":"bob","password":"pw"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "shared-key")
		loginHandler.ServeHTTP(httptest.NewRecorder(), req)
	}
	if users.loginCalls != 2 || users.registrationCalls != 1 || len(store.idemRecords) != 3 {
		t.Fatalf("preauth isolation calls login=%d register=%d records=%d; want 2, 1, 3", users.loginCalls, users.registrationCalls, len(store.idemRecords))
	}

	rooms := &roomServiceFake{}
	roomHandler := user.NewHandler(rooms, store)
	call := func() {
		req := httptest.NewRequest(http.MethodPost, "/room/user", strings.NewReader(`{"type":"createRoom","sessionId":"sid"}`))
		req.Header.Set("Idempotency-Key", "shared-key")
		roomHandler.ServeHTTP(httptest.NewRecorder(), req)
	}
	store.userID = "alice-user"
	call()
	call()
	store.userID = "bob-user"
	call()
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
func (s *roomServiceFake) EndGame(ctx context.Context, _ *roompb.EndGameRequest) (*roompb.EndGameResponse, error) {
	s.record(ctx)
	return &roompb.EndGameResponse{Result: true}, nil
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
	response, marker := requestWithMarker(login.NewHandler(users, store), `{"type":"login","accountId":"alice","password":"pw"}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"sessionId":"sid"`) {
		t.Fatalf("login response = (%d, %q)", response.Code, response.Body.String())
	}
	if users.ctxValue != marker || store.ctxValue != marker || store.createdID != "sid:alice" {
		t.Fatalf("context/store propagation = user:%v store:%v created:%q", users.ctxValue, store.ctxValue, store.createdID)
	}

	store.authID = "alice"
	response, marker = requestWithMarker(sessionlogin.NewHandler(store), `{"sessionId":"sid"}`)
	if response.Code != http.StatusOK || store.ctxValue != marker {
		t.Fatalf("session login response = (%d, %q), context=%v", response.Code, response.Body.String(), store.ctxValue)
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
		{name: "Redis unavailable", store: &httpStoreFake{generateErr: internalerrors.ErrRedisUnavailable}, users: &userDataFake{}, status: http.StatusServiceUnavailable, message: "Redis service unavailable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, _ := requestWithMarker(login.NewHandler(test.users, test.store), `{"type":"login","accountId":"alice","password":"pw"}`)
			if response.Code != test.status || (test.message != "" && !strings.Contains(response.Body.String(), test.message)) {
				t.Fatalf("login response = (%d, %q), want status %d containing %q", response.Code, response.Body.String(), test.status, test.message)
			}
		})
	}
}

func TestRoomHandlersUseInjectedInterfacesAndPropagateContext(t *testing.T) {
	store := &httpStoreFake{userID: "alice"}
	rooms := &roomServiceFake{}
	tests := []struct {
		name    string
		handler http.Handler
		body    string
	}{
		{"create room", user.NewHandler(rooms, store), `{"type":"createRoom","sessionId":"sid"}`},
		{"set preparation", prep.NewHandler(rooms, store), `{"type":"setPreparation","sessionId":"sid","roomId":"r","targetStatus":true}`},
		{"end game", endgame.NewHandler(rooms, store), `{"type":"endGame","roomId":"r"}`},
		{"room info", roomhandler.NewHandler(rooms, store), `{"type":"getRoomInfo","sessionId":"sid","roomId":"r"}`},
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
