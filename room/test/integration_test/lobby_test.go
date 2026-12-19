package service

import (
	pb "room/proto/gen"
	"testing"
)

func TestLobbyRPC(t *testing.T) {
	c := resilienceRedis(t)
	rpc := newRoomRPCClient(t, c)
	reserveCompletionTestMessages(t, c, "create-lobby", "change-mode")
	room, e := rpc.CreateRoom(t.Context(), &pb.CreateRoomRequest{UserId: "owner", RoomType: "match", GameMode: "duo", TeamId: 2, MessageId: "create-lobby"})
	if e != nil {
		t.Fatal(e)
	}
	info := func() *pb.GetRoomInfoResponse {
		r, e := rpc.GetRoomInfo(t.Context(), &pb.GetRoomInfoRequest{RoomId: room.RoomId})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	if r := info(); r.Teams["owner"] != 2 || r.MaximumSize != 3 || r.GameMode != "duo" {
		t.Fatal(r)
	}
	for range 2 {
		_, e = rpc.LobbyAction(t.Context(), &pb.LobbyActionRequest{RoomId: room.RoomId, UserId: "owner", MessageId: "change-mode", Action: "setMode", GameMode: "solo"})
		if e != nil {
			t.Fatal(e)
		}
	}
	if r := info(); r.GameMode != "solo" || len(r.Teams) != 0 {
		t.Fatal(r)
	}
}
