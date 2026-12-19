package integrationtest

import (
	"context"
	gameclient "gateway/internal/client/game"
	"gateway/internal/client/retry"
	roomclient "gateway/internal/client/room"
	"gateway/internal/middleware"
	"gateway/internal/service/auth"
	handler "gateway/internal/service/html/room/room"
	gamepb "gateway/proto/game/gen"
	roompb "gateway/proto/room/gen"
	"google.golang.org/grpc"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type startRoom struct {
	roompb.UnimplementedRoomServiceServer
	rollback chan *roompb.EndGameRequest
}

func (s *startRoom) StartGame(ctx context.Context, r *roompb.StartGameRequest) (*roompb.StartGameResponse, error) {
	return &roompb.StartGameResponse{Result: r.RoomId == "r" && r.UserId == "host", GameInstanceId: "match", GameMode: r.GameMode, UserIds: []string{"host", "z", "a", "b"}}, nil
}
func (s *startRoom) EndGame(ctx context.Context, r *roompb.EndGameRequest) (*roompb.EndGameResponse, error) {
	s.rollback <- r
	return &roompb.EndGameResponse{Result: true}, nil
}

type startIDs struct{}

func (startIDs) GenerateMessageID(context.Context) (string, error) { return "request", nil }

type startGamePeer struct {
	gamepb.UnimplementedGameServiceServer
	mode     string
	controls chan *gamepb.GameControl
}

func (s *startGamePeer) Connect(stream gamepb.GameService_ConnectServer) error {
	for {
		m, e := stream.Recv()
		if e != nil {
			return e
		}
		c := m.GetGameControl()
		if c == nil {
			continue
		}
		s.controls <- c
		state := gamepb.InstanceState_INSTANCE_STATE_RUNNING
		if c.Action == gamepb.ControlAction_CONTROL_ACTION_STOP {
			state = gamepb.InstanceState_INSTANCE_STATE_STOPPED
		} else if s.mode == "lost" {
			continue
		} else if s.mode == "reject" {
			state = gamepb.InstanceState_INSTANCE_STATE_FAILED
		}
		reply := func(key string, state gamepb.InstanceState) error {
			return stream.Send(&gamepb.GameMessage{RequestId: key, Body: &gamepb.GameMessage_InstanceStatus{InstanceStatus: &gamepb.InstanceStatus{InstanceId: c.InstanceId, State: state}}})
		}
		if e := reply("wrong-request", gamepb.InstanceState_INSTANCE_STATE_FAILED); e != nil {
			return e
		}
		if e := reply(m.RequestId, state); e != nil {
			return e
		}
	}
}

func TestStartGameHTTPStream(t *testing.T) {
	for _, mode := range []string{"success", "reject", "lost"} {
		t.Run(mode, func(t *testing.T) {
			r := &startRoom{rollback: make(chan *roompb.EndGameRequest, 3)}
			addr := startGRPCListener(t, func(g *grpc.Server) { roompb.RegisterRoomServiceServer(g, r) })
			rooms, e := roomclient.NewClientWithRetryPolicy(addr, retry.Policy{MaxAttempts: 1, Interval: time.Millisecond})
			if e != nil {
				t.Fatal(e)
			}
			defer rooms.Close()
			peer := &startGamePeer{mode: mode, controls: make(chan *gamepb.GameControl, 3)}
			gameAddr := startGRPCListener(t, func(g *grpc.Server) { gamepb.RegisterGameServiceServer(g, peer) })
			games, e := gameclient.NewClient(gameAddr, "gw", rooms, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer games.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go games.Run(ctx)
			tokens, e := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "gw", Audience: "test", TTL: time.Minute, Algorithm: "HS256"})
			if e != nil {
				t.Fatal(e)
			}
			tok, e := tokens.Issue("host")
			if e != nil {
				t.Fatal(e)
			}
			req := httptest.NewRequest("POST", "/room/room", strings.NewReader(`{"type":"startGame","roomId":"r","game_mode":"duo"}`))
			req.Header.Set("Authorization", "Bearer "+tok.Value)
			w := httptest.NewRecorder()
			middleware.JWT(tokens, handler.NewHandler(rooms, startIDs{}, games)).ServeHTTP(w, req)
			if len(peer.controls) == 0 {
				t.Fatalf("no START: %d %s", w.Code, w.Body)
			}
			if c := <-peer.controls; c.GameMode != "duo" || strings.Join(c.UserIds, ",") != "host,z,a,b" || c.RoomId != "r" || c.InstanceId != "match" || c.Action != gamepb.ControlAction_CONTROL_ACTION_START {
				t.Fatal(c)
			}
			if mode == "success" {
				if w.Code != 200 || !strings.Contains(w.Body.String(), "match") || len(r.rollback) != 0 {
					t.Fatal(w.Code, w.Body)
				}
				return
			}
			if w.Code != 503 || len(r.rollback) != 1 {
				t.Fatal(w.Code, w.Body)
			}
			if x := <-r.rollback; x.RoomId != "r" || x.GameInstanceId != "match" || x.MessageId != "start-rollback:match" {
				t.Fatal(x)
			}
			if mode == "lost" && (len(peer.controls) != 1 || (<-peer.controls).Action != gamepb.ControlAction_CONTROL_ACTION_STOP) {
				t.Fatal("missing compensating STOP")
			}
		})
	}
}
