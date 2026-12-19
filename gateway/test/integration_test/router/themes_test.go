package router_test

import (
	"context"
	"encoding/json"
	"gateway/internal/client/transport"
	"gateway/internal/client/userdata"
	"gateway/internal/router"
	"gateway/internal/service/auth"
	pb "gateway/proto/userdata/gen"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type publicProfile struct {
	themeIDs
	Portrait, Frame     int
	Nickname, Signature string
	HasPortrait, HasBio bool
}

type themeIDs struct {
	Card int `json:"card"`
	Home int `json:"home"`
}

type themeAccounts struct {
	pb.UnimplementedUserDataServiceServer
}

func (themeAccounts) ResolvePlayerId(_ context.Context, r *pb.PlayerIdRequest) (*pb.PlayerIdResponse, error) {
	id := "111111111111"
	if r.GetAccountId() == "b" {
		id = "222222222222"
	}
	return &pb.PlayerIdResponse{PlayerId: id, AccountId: r.GetAccountId()}, nil
}

type themeGrants struct {
	pb.UnimplementedAssetServiceServer
}

func (themeGrants) ListCosmetics(_ context.Context, r *pb.CosmeticRequest) (*pb.CosmeticResponse, error) {
	res := &pb.CosmeticResponse{PlayerId: r.PlayerId}
	if r.PlayerId == "111111111111" {
		res.Items = []*pb.Cosmetic{{Kind: "card", CosmeticId: 5}, {Kind: "card", CosmeticId: 1}, {Kind: "home", CosmeticId: 2}, {Kind: "home", CosmeticId: 4}, {Kind: "portrait", CosmeticId: 8}, {Kind: "frame", CosmeticId: 4}}
	}
	return res, nil
}

func TestThemeSync(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pb.RegisterUserDataServiceServer(server, themeAccounts{})
	pb.RegisterAssetServiceServer(server, themeGrants{})
	go server.Serve(listener)
	defer server.Stop()
	dial := transport.Dial
	transport.Dial = func(address, service string) (*grpc.ClientConn, error) {
		if address == listener.Addr().String() && service == "userdata" {
			return grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
		}
		return dial(address, service)
	}
	defer func() { transport.Dial = dial }()
	users, err := userdata.NewClient(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer users.Close()
	srv := miniredis.RunT(t)
	db := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer db.Close()
	jwt, err := auth.NewJWTService(auth.JWTConfig{Secret: []byte(strings.Repeat("x", 32)), Issuer: "test", Audience: "test", TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(users, db, nil, time.Second, jwt, nil, nil)
	request := func(user, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/profile/themes", strings.NewReader(body))
		if user != "" {
			token, err := jwt.Issue(user)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token.Value)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	request("", `{}`, 401)
	srv.Set("profile:theme:v1:b", `{"card":5,"home":2}`)
	if strings.Contains(request("b", `{}`, 200), `"card":5`) {
		t.Fatal("unverified legacy selection")
	}
	request("b", `{"save":true,"card":5,"home":2}`, 403)
	request("b", `{"savePortrait":true,"portrait":8,"frame":4}`, 403)
	request("a", `{"save":true,"home":1}`, 403)
	request("a", `{"save":true,"card":2}`, 403)
	request("a", `{"save":true,"card":1,"savePortrait":true,"portrait":1,"saveBio":true,"nickname":"blocked"}`, 403)
	if got := request("a", `{}`, 200); strings.Contains(got, "blocked") || strings.Contains(got, `"card":1`) {
		t.Fatal("partial profile write")
	}
	request("a", `{"savePortrait":true,"portrait":8,"frame":1}`, 403)
	request("a", `{"save":true,"card":5,"home":2}`, 200)
	request("b", `{"save":true,"user":"a","card":2}`, 400)
	request("b", `{"save":true,"home":5}`, 400)
	var out struct {
		Self  themeIDs
		Items []themeIDs
	}
	raw := request("b", `{"ids":["b","a"]}`, 200)
	if json.Unmarshal([]byte(raw), &out) != nil || len(out.Items) != 2 || out.Items[1] != (themeIDs{5, 2}) || out.Self != (themeIDs{}) || out.Items[0] != out.Self {
		t.Fatal(raw)
	}
	request("a", `{"save":true,"card":0,"home":0}`, 200)
	if strings.Contains(request("b", `{"ids":["a"]}`, 200), `"card":5`) {
		t.Fatal("reset failed")
	}
	request("a", `{"savePortrait":true,"portrait":8,"frame":4,"saveBio":true,"nickname":"星野澪","signature":"一起打联赛吧！"}`, 200)
	request("b", `{"saveBio":true,"nickname":"月白","signature":"晚上见"}`, 200)
	request("b", `{"saveBio":true,"nickname":"  "}`, 400)
	request("a", `{"savePortrait":true,"portrait":9,"frame":0}`, 400)
	request("a", `{"savePortrait":true,"frame":5}`, 400)
	request("a", `{"saveBio":true,"nickname":"1234567890123"}`, 400)
	request("a", `{"saveBio":true,"nickname":"名字","signature":"123456789012345678901234567890123"}`, 400)
	request("b", `{"saveBio":true,"nickname":"假冒","id":"a"}`, 400)
	request("a", `{"save":true,"home":4,"card":1}`, 200)
	type view struct {
		Self  publicProfile
		Items []publicProfile
	}
	read := func() publicProfile {
		t.Helper()
		var data view
		raw := request("b", `{"ids":["a","unknown"]}`, 200)
		if json.Unmarshal([]byte(raw), &data) != nil || len(data.Items) != 2 || data.Self.Nickname != "月白" || data.Items[1].HasBio || data.Items[1].HasPortrait {
			t.Fatal(raw)
		}
		return data.Items[0]
	}
	if row := read(); !row.HasBio || !row.HasPortrait || row.Nickname != "星野澪" || row.Signature != "一起打联赛吧！" || row.Portrait != 8 || row.Frame != 4 || row.Home != 4 || row.Card != 1 {
		t.Fatal(row)
	}
	request("a", `{"saveBio":true,"nickname":"星月","signature":""}`, 200)
	if row := read(); row.Signature != "" || row.Nickname != "星月" || row.Portrait != 8 || row.Frame != 4 {
		t.Fatal(row)
	}
	request("a", `{"savePortrait":true,"frame":0,"portrait":0}`, 200)
	if row := read(); !row.HasPortrait || row.Portrait != 0 || row.Frame != 0 || row.Nickname != "星月" || row.Card != 1 {
		t.Fatal(row)
	}
}
