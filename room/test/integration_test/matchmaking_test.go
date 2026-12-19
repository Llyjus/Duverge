package service

import (
	"encoding/json"
	"fmt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"room/internal/entity"
	"room/internal/operation"
	pb "room/proto/gen"
	"slices"
	"testing"
)

func TestSearchAndReturn(t *testing.T) {
	for _, tc := range []struct {
		kind, mode string
		sizes      []int
	}{
		{"match", "duo", []int{3, 1}}, {"ranked", "solo", []int{2, 2}}, {"league", "solo", []int{1, 1, 1, 1}}, {"league", "duo", []int{2, 2}}, {"ranked", "duo", []int{1, 1, 2}},
	} {
		t.Run(tc.kind+tc.mode, func(t *testing.T) {
			c := resilienceRedis(t)
			rpc := newRoomRPCClient(t, c)
			ctx := t.Context()
			var parties []entity.Room
			var start *pb.StartGameResponse
			for j, size := range tc.sizes {
				id := fmt.Sprintf("%s%s%d", tc.kind, tc.mode, j)
				p := entity.Room{RoomID: id, HosterID: id, Status: "waiting"}
				for n := range size {
					p.UserIDs = append(p.UserIDs, id+string(rune('a'+n)))
				}
				p.HosterID = p.UserIDs[0]
				if e := p.Configure(entity.Options{Kind: tc.kind, Mode: tc.mode}); e != nil {
					t.Fatal(e)
				}
				p.Prepared = slices.Clone(p.UserIDs)
				storeRoomForCompletionTest(t, c, p)
				parties = append(parties, p)
				reserveCompletionTestMessages(t, c, "start"+id)
				req := &pb.StartGameRequest{RoomId: id, UserId: p.HosterID, MessageId: "start" + id}
				if p.Kind == entity.League {
					req.LeagueEligibleIds = p.UserIDs
				}
				var e error
				start, e = rpc.StartGame(ctx, req)
				if e != nil {
					t.Fatal(e)
				}
				if start.RoomType != tc.kind || start.Searching != (j < len(tc.sizes)-1) || start.Searching != (start.GameInstanceId == "") {
					t.Fatal(start)
				}
				if again, e := rpc.StartGame(ctx, req); e != nil || again.RoomType != tc.kind || again.GameInstanceId != start.GameInstanceId || again.Searching != start.Searching {
					t.Fatal(again, e)
				}
			}
			root := parties[len(parties)-1]
			if len(start.UserIds) != 4 || start.GameMode != tc.mode {
				t.Fatal(start)
			}
			for _, p := range parties {
				info, e := rpc.GetRoomInfo(ctx, &pb.GetRoomInfoRequest{RoomId: p.RoomID})
				if e != nil || info.RoomId != root.RoomID || len(info.UserIds) != 4 || info.GameInstanceId != start.GameInstanceId {
					t.Fatal(info, e)
				}
				if c.ZCard(ctx, p.QueueKey()).Val() != 0 {
					t.Fatal("left in queue")
				}
			}
			if e := operation.CompleteGame(c, root.RoomID, start.GameInstanceId, "game-completion:"+start.GameInstanceId); e != nil {
				t.Fatal(e)
			}
			for _, p := range parties {
				r, e := operation.GetRoom(c, p.RoomID)
				if e != nil || !slices.Equal(r.UserIDs, p.UserIDs) || r.Status != "waiting" || len(r.Prepared) != 0 || r.MaximumSize != p.MaximumSize {
					t.Fatal(r, e)
				}
				for _, u := range p.UserIDs {
					var s entity.UserStatus
					raw, e := c.Get(ctx, "user_status:"+u).Bytes()
					if e != nil || json.Unmarshal(raw, &s) != nil || s.Status != "in_room" || s.RoomID != p.RoomID || p.Teams[u] != r.Teams[u] {
						t.Fatal(s, e)
					}
				}
			}
		})
	}
}
func TestCancelSearchRPC(t *testing.T) {
	c := resilienceRedis(t)
	rpc := newRoomRPCClient(t, c)
	ctx := t.Context()
	r := entity.Room{RoomID: "cancel", Kind: "league", Mode: "solo", MaximumSize: 1, UserIDs: []string{"a"}, Prepared: []string{"a"}, HosterID: "a", Status: "waiting"}
	storeRoomForCompletionTest(t, c, r)
	reserveCompletionTestMessages(t, c, "start-cancel", "cancel-search")
	if res, e := rpc.StartGame(ctx, &pb.StartGameRequest{RoomId: r.RoomID, UserId: "a", LeagueEligibleIds: r.UserIDs, MessageId: "start-cancel"}); e != nil || !res.Searching {
		t.Fatal(res, e)
	}
	_, e := rpc.LobbyAction(ctx, &pb.LobbyActionRequest{RoomId: r.RoomID, UserId: "a", Action: "cancelSearch", MessageId: "cancel-search"})
	if e != nil || c.ZCard(ctx, r.QueueKey()).Val() != 0 {
		t.Fatal(e)
	}
}

func TestConcurrentLeagueSearch(t *testing.T) {
	c := resilienceRedis(t)
	rpc := newRoomRPCClient(t, c)
	ctx := t.Context()
	type reply struct {
		result *pb.StartGameResponse
		err    error
	}
	gate := make(chan struct{})
	done := make(chan reply, 8)
	for j := range 8 {
		id := fmt.Sprintf("lobby%d", j)
		r := entity.Room{RoomID: id, Kind: "league", Mode: "solo", MaximumSize: 1, UserIDs: []string{id}, Prepared: []string{id}, HosterID: id, Status: "waiting"}
		storeRoomForCompletionTest(t, c, r)
		reserveCompletionTestMessages(t, c, "search-"+id)
		go func() {
			<-gate
			res, e := rpc.StartGame(ctx, &pb.StartGameRequest{RoomId: id, UserId: id, LeagueEligibleIds: r.UserIDs, MessageId: "search-" + id})
			done <- reply{res, e}
		}()
	}
	close(gate)
	seen := map[string]bool{}
	for range 8 {
		v := <-done
		if v.err != nil {
			t.Error(v.err)
			continue
		}
		if v.result.Searching {
			continue
		}
		if len(v.result.UserIds) != 4 {
			t.Error(v.result)
		}
		for _, u := range v.result.UserIds {
			if seen[u] {
				t.Error("duplicate placement", u)
			}
			seen[u] = true
		}
	}
	if len(seen) != 8 {
		t.Fatal("unmatched seats", seen)
	}
}

func TestShortRoomAuthority(t *testing.T) {
	c := resilienceRedis(t)
	rpc := newRoomRPCClient(t, c)
	for _, n := range []int{2, 3} {
		id := fmt.Sprintf("short%d", n)
		users := []string{"a", "b", "c"}[:n]
		r := entity.Room{RoomID: id, UserIDs: users, HosterID: "a", Status: "waiting"}
		if e := r.Configure(entity.Options{Kind: "custom", Mode: "solo"}); e != nil {
			t.Fatal(e)
		}
		r.Prepared = slices.Clone(users)
		storeRoomForCompletionTest(t, c, r)
		reserveCompletionTestMessages(t, c, id)
		start, e := rpc.StartGame(t.Context(), &pb.StartGameRequest{UserId: "a", RoomId: id, MessageId: id})
		if e != nil || start.GameMode != "solo" || !slices.Equal(start.UserIds, users) || start.Searching {
			t.Fatal(start, e)
		}
	}
}

func TestLeagueChecksCurrentMembers(t *testing.T) {
	c := resilienceRedis(t)
	rpc := newRoomRPCClient(t, c)
	ctx := t.Context()
	reserveCompletionTestMessages(t, c, "league-create", "league-invite", "league-join", "league-ready-host", "league-ready-guest", "league-start")
	create := &pb.CreateRoomRequest{UserId: "host", RoomType: "league", GameMode: "duo", MessageId: "league-create"}
	if _, err := rpc.CreateRoom(ctx, create); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unverified creator: %v", err)
	}
	create.LeagueEligibleIds = []string{"host"}
	room, err := rpc.CreateRoom(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	id := room.RoomId
	if _, err := rpc.LobbyAction(ctx, &pb.LobbyActionRequest{RoomId: id, UserId: "host", Action: "inviteTeammate", TargetId: "guest", MessageId: "league-invite"}); err != nil {
		t.Fatal(err)
	}
	guest, err := json.Marshal(entity.UserStatus{UserID: "guest", Status: entity.UserStatusInLobby})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set(ctx, "user_status:guest", guest, 0).Err(); err != nil {
		t.Fatal(err)
	}
	join := &pb.JoinRoomRequest{RoomId: id, UserId: "guest", LeagueEligibleIds: []string{"host"}, MessageId: "league-join"}
	if _, err := rpc.JoinRoom(ctx, join); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unverified invitee: %v", err)
	}
	join.LeagueEligibleIds = []string{"guest"}
	if _, err := rpc.JoinRoom(ctx, join); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"host", "guest"} {
		if _, err := rpc.SetPreparation(ctx, &pb.SetPreparationRequest{RoomId: id, UserId: user, TargetStatus: true, MessageId: "league-ready-" + user}); err != nil {
			t.Fatal(err)
		}
	}
	start := &pb.StartGameRequest{RoomId: id, UserId: "host", MessageId: "league-start"}
	for _, ids := range [][]string{nil, {"guest"}, {"host", "former-guest"}} {
		start.LeagueEligibleIds = ids
		if _, err := rpc.StartGame(ctx, start); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("stale roster %v: %v", ids, err)
		}
	}
	current := loadIntegrationRoom(t, c, id)
	if current.Status != entity.RoomStatusWaiting || c.ZCard(ctx, current.QueueKey()).Val() != 0 {
		t.Fatal("unverified roster entered search")
	}
	start.LeagueEligibleIds = []string{"host", "guest"}
	if res, err := rpc.StartGame(ctx, start); err != nil || !res.Searching {
		t.Fatal(res, err)
	}
}
