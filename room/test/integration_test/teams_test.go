package service

import (
	"encoding/json"
	"room/internal/entity"
	"room/internal/operation"
	"room/internal/service"
	pb "room/proto/gen"
	"slices"
	"testing"
)

func TestConcurrentTeamSeats(t *testing.T) {
	c := resilienceRedis(t)
	room, e := service.CreateConfiguredRoom(c, "owner", entity.Options{Mode: "duo", Team: 1})
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 2)
	for _, u := range []string{"left", "right"} {
		data, _ := json.Marshal(entity.UserStatus{UserID: u, Status: entity.UserStatusInLobby})
		if e = c.Set(t.Context(), "user_status:"+u, data, 0).Err(); e != nil {
			t.Fatal(e)
		}
		go func() { done <- service.AddUserToTeam(c, room, u, 1) }()
	}
	if (<-done == nil) == (<-done == nil) {
		t.Fatal("expected one winner")
	}
	r, e := operation.GetRoom(c, room)
	if e != nil || len(r.Teams) != 2 {
		t.Fatal(r, e)
	}
}
func TestSelectedTeamStartRPC(t *testing.T) {
	c := resilienceRedis(t)
	r := entity.Room{RoomID: "pick", UserIDs: []string{"one", "two", "three", "four"}, HosterID: "one", Status: "waiting"}
	if e := r.Configure(entity.Options{Mode: "duo"}); e != nil {
		t.Fatal(e)
	}
	r.Prepared = slices.Clone(r.UserIDs)
	storeRoomForCompletionTest(t, c, r)
	reserveCompletionTestMessages(t, c, "selected-start")
	result, e := newRoomRPCClient(t, c).StartGame(t.Context(), &pb.StartGameRequest{RoomId: r.RoomID, UserId: "one", MessageId: "selected-start"})
	if e != nil || result.GameMode != "duo" || !slices.Equal(result.UserIds, []string{"one", "three", "two", "four"}) {
		t.Fatal(result, e)
	}
}
