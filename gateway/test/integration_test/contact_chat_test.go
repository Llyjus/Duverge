package integrationtest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	gameclient "gateway/internal/client/game"
	"gateway/internal/service/tcp/chat"
	"gateway/internal/service/tcp/connection"
	tcpgame "gateway/internal/service/tcp/game"
	"gateway/internal/service/tcp/protocol"
	pb "gateway/proto/game/gen"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
)

type contactPeer struct {
	pb.UnimplementedGameServiceServer
	actions chan *pb.PlayerAction
}

func (p *contactPeer) Connect(stream pb.GameService_ConnectServer) error {
	for {
		req, err := stream.Recv()
		if err != nil {
			return err
		}
		action := req.GetPlayerAction()
		if action == nil {
			continue
		}
		p.actions <- action
		var msg protocol.PrivateChatMessage
		accepted := json.Unmarshal(action.Payload, &msg) == nil && msg.To == "b" && msg.Type == "emoji" && msg.Content == "👍" && msg.SentAt > 0 && msg.MessageID != ""
		reply := &pb.ActionResponse{UserId: "a", InstanceId: "m", Accepted: accepted}
		if err = stream.Send(&pb.GameMessage{RequestId: req.RequestId, Body: &pb.GameMessage_ActionResponse{ActionResponse: reply}}); err != nil {
			return err
		}
		if accepted && action.ActionType == "contactChat" {
			b := &pb.Broadcast{InstanceId: "m", TargetUserIds: []string{"b"}, Topic: "contactChat", Payload: []byte(`{"from":"a","to":"b","type":"emoji","content":"👍"}`)}
			if err = stream.Send(&pb.GameMessage{Body: &pb.GameMessage_Broadcast{Broadcast: b}}); err != nil {
				return err
			}
		}
	}
}

func TestContactChatStream(t *testing.T) {
	peer := &contactPeer{actions: make(chan *pb.PlayerAction, 3)}
	addr := startGRPCListener(t, func(g *grpc.Server) { pb.RegisterGameServiceServer(g, peer) })
	client, err := gameclient.NewClient(addr, "gw", &startRoom{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cache := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	defer db.Close()
	m := connection.NewConnectionManager()
	var saved []string
	m.PersistPrivate = func(_ context.Context, id, from, to, kind, content string, at int64) error {
		saved = append(saved, content)
		return nil
	}
	tcpgame.Bind(m, db, client)
	go client.Run(ctx)
	a, b := openViewSocket(t, m, "a", false), openViewSocket(t, m, "b", false)
	for _, socket := range []viewSocket{a, b} {
		cache.Set("session_account:"+socket.session.UserID, "session:"+socket.session.ConnectionID)
		cache.Set("user_status:"+socket.session.UserID, `{"status":"in_game","room_id":"r"}`)
	}
	cache.Set("room:r", `{"roomId":"r","status":"in_game","gameInstanceId":"m","userIds":["a","b"]}`)
	if err = m.Game(ctx, a.session, protocol.Message{Data: []byte(`{"type":"playerAction","room_id":"r","instance_id":"m","action_type":"contactChat"}`)}); !errors.Is(err, protocol.ErrForbidden) {
		t.Fatal(err)
	}
	send := func(data string) error { return chat.HandleChat(a.session, m, db, ctx, []byte(data)) }
	text := `{"type":"private","data":{"to":"b","type":"text","content":"hello"}}`
	if err = send(text); !errors.Is(err, protocol.ErrForbidden) {
		t.Fatal(err)
	}
	b.empty(t)
	if err = send(`{"type":"private","data":{"from":"fake","to":"b","type":"emoji","content":"👍"}}`); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0] != "👍" {
		t.Fatal(saved)
	}
	for _, kind := range []string{"checkContact", "checkContact", "contactChat"} {
		action := <-peer.actions
		if action.ActionType != kind || action.UserId != "a" || action.Sequence != 0 || action.InstanceId != "m" {
			t.Fatal(action)
		}
	}
	check := func(want string) {
		var packet struct {
			Type string
			Data protocol.ChatPost
		}
		raw := b.read(t)
		if json.Unmarshal(raw, &packet) != nil || packet.Type != "chat" || packet.Data.SenderID != "a" || packet.Data.Content != want || packet.Data.MessageID == "" {
			t.Fatal(string(raw))
		}
	}
	check("👍")
	a.empty(t)
	b.empty(t)
	for _, user := range []string{"a", "b"} {
		cache.Set("user_status:"+user, `{"status":"in_lobby"}`)
	}
	done := make(chan error, 1)
	go func() { done <- send(text) }()
	check("hello")
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestContactChatTarget(t *testing.T) {
	m := connection.NewConnectionManager()
	c := &gameclient.Client{}
	tcpgame.Bind(m, nil, c)
	b := openViewSocket(t, m, "b", false)
	for _, tc := range []struct {
		instance, to string
		all          bool
		targets      []string
	}{
		{"m", "a", false, []string{"b"}}, {"other", "b", false, []string{"b"}}, {"m", "b", true, []string{"b"}}, {"m", "b", false, []string{"b", "c"}},
	} {
		c.OnBroadcast(&pb.Broadcast{Topic: "contactChat", InstanceId: tc.instance, ToAllPlayers: tc.all, TargetUserIds: tc.targets, Payload: []byte(`{"from":"z","to":"` + tc.to + `","type":"text","content":"secret"}`)})
	}
	b.empty(t)
}
