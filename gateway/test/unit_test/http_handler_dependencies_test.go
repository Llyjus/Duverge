package unittest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	internalerrors "gateway/internal/errors"
	"gateway/internal/service/html/login"
	endgame "gateway/internal/service/html/room/endGame"
	roomhandler "gateway/internal/service/html/room/room"
	"gateway/internal/service/html/room/user"
	prep "gateway/internal/service/html/room/userPreparation"
	sessionlogin "gateway/internal/service/html/sessionLogin"
	roompb "gateway/proto/room/gen"
	userdatapb "gateway/proto/userdata/gen"
)

type httpStoreFake struct {
	generateErr error
	authID      string
	userID      string
	createdID   string
	ctxValue    any
}

func (s *httpStoreFake) GenerateMessageID(ctx context.Context) (string, error) {
	s.ctxValue = ctx.Value(contextKey{})
	if s.generateErr != nil {
		return "", s.generateErr
	}
	return "message-id", nil
}
func (s *httpStoreFake) CreateSession(ctx context.Context, sessionID, accountID string) (string, error) {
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
	loginErr error
	ctxValue any
}

func (s *userDataFake) UserLogin(ctx context.Context, req *userdatapb.UserLoginRequest) (*userdatapb.UserLoginResponse, error) {
	s.ctxValue = ctx.Value(contextKey{})
	if s.loginErr != nil {
		return nil, s.loginErr
	}
	return &userdatapb.UserLoginResponse{MessageId: req.MessageId, Result: true, SessionId: "sid"}, nil
}
func (s *userDataFake) UserRegistration(ctx context.Context, req *userdatapb.UserRegistrationRequest) (*userdatapb.UserRegistrationResponse, error) {
	s.ctxValue = ctx.Value(contextKey{})
	return &userdatapb.UserRegistrationResponse{MessageId: req.MessageId, Result: true}, nil
}

type roomServiceFake struct{ ctxValue any }

func (s *roomServiceFake) record(ctx context.Context) { s.ctxValue = ctx.Value(contextKey{}) }
func (s *roomServiceFake) GetRoomInfo(ctx context.Context, _ *roompb.GetRoomInfoRequest) (*roompb.GetRoomInfoResponse, error) {
	s.record(ctx)
	return &roompb.GetRoomInfoResponse{UserIds: []string{"alice"}}, nil
}
func (s *roomServiceFake) CreateRoom(ctx context.Context, _ *roompb.CreateRoomRequest) (*roompb.CreateRoomResponse, error) {
	s.record(ctx)
	return &roompb.CreateRoomResponse{RoomId: "room-id"}, nil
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
