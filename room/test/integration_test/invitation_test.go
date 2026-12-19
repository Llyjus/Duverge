package service

import (
	"room/internal/entity"
	"room/internal/operation"
	"testing"
	"time"
)

func TestInvitationMustBeLiveAndIsConsumed(t *testing.T) {
	c := resilienceRedis(t)
	ctx := t.Context()
	r := entity.Room{RoomID: "12345", Kind: "custom", Mode: "solo", MaximumSize: 4, UserIDs: []string{"a"}, HosterID: "a", Status: "waiting"}
	storeRoomForCompletionTest(t, c, r)
	if err := c.Set(ctx, "user_status:b", `{"user_id":"b","status":"in_lobby"}`, 0).Err(); err != nil {
		t.Fatal(err)
	}
	join := func(from string) error { return operation.JoinTeamWithEligibility(c, "12345", "b", 0, nil, from) }
	key := "invite:v1:12345:b"
	if join("a") == nil {
		t.Fatal("expired invitation accepted")
	}
	if err := c.Set(ctx, key, "a", 30*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if join("someone") == nil {
		t.Fatal("wrong inviter accepted")
	}
	if err := join("a"); err != nil {
		t.Fatal(err)
	}
	if c.Exists(ctx, key).Val() != 0 {
		t.Fatal("invitation was not consumed")
	}
	if err := c.Set(ctx, "invite:v1:12345:c", "b", 30*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.SAdd(ctx, "invite:sent:v1:12345:b", "c").Err(); err != nil {
		t.Fatal(err)
	}
	if err := operation.ExitRoom(c, "12345", "b"); err != nil {
		t.Fatal(err)
	}
	if c.Exists(ctx, "invite:v1:12345:c").Val() != 0 {
		t.Fatal("invitation survived exit")
	}
}
