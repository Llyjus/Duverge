package integrationtest

import (
	"context"
	"gateway/internal/client/userdata"
	"gateway/internal/router"
	pb "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type chatPageServer struct {
	pb.UnimplementedPrivateChatServiceServer
}

func (chatPageServer) Conversations(_ context.Context, req *pb.ConversationPage) (*pb.ConversationList, error) {
	const peer = "234567890123"
	post := &pb.PrivatePost{Cursor: 8, SenderId: peer, RecipientId: req.PlayerId, MessageId: "message", Content: "private"}
	row := &pb.ConversationSummary{PeerId: peer, Latest: post, UnreadCount: 1}
	result := &pb.ConversationList{Items: []*pb.ConversationSummary{row}, TotalUnreadCount: 3}
	switch req.Before {
	case 12:
		post.RecipientId = "345678901234"
	case 11:
		result.Items = append(result.Items, row)
	case 10:
		result.TotalUnreadCount = 0
	}
	return result, nil
}

func (chatPageServer) Older(_ context.Context, req *pb.OlderPage) (*pb.ChatHistory, error) {
	post := &pb.PrivatePost{Cursor: 8, SenderId: "234567890123", RecipientId: req.PlayerId, MessageId: "message", Content: "private"}
	return &pb.ChatHistory{Items: []*pb.PrivatePost{post}}, nil
}

func TestChatPagingBoundaries(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterUserDataServiceServer(s, directoryServer{})
		pb.RegisterPrivateChatServiceServer(s, chatPageServer{})
	})
	client, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	jwt := testJWTService(t)
	token, err := jwt.Issue("private-a")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(client, nil, nil, time.Second, jwt, nil, nil)
	request := func(path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		got := w.Body.String()
		if w.Code != want || want != 200 && strings.Contains(got, "private") {
			t.Fatalf("%s %s: %d %q", path, body, w.Code, got)
		}
		return got
	}
	const list = "/chat/conversations"
	const history = "/chat/history"
	for _, invalid := range []string{`{"limit":101}`, `{"before":-1}`, `{"playerId":"234567890123"}`} {
		request(list, invalid, 400)
	}
	for _, bad := range []string{`{"before":12}`, `{"before":11}`, `{"before":10}`, `{"before":8}`} {
		request(list, bad, 503)
	}
	if got := request(list, "{}", 200); !strings.Contains(got, `"totalUnreadCount":3`) || !strings.Contains(got, `"unreadCount":1`) {
		t.Fatal(got)
	}
	request(history, `{"before":0}`, 400)
	request(history, `{"peerId":"234567890123","after":0,"before":0}`, 400)
	request(history, `{"peerId":"345678901234","before":0}`, 503)
	request(history, `{"peerId":"234567890123","before":8}`, 503)
	request(history, `{"peerId":"234567890123","before":0}`, 200)
}
