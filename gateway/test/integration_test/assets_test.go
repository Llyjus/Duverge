package integrationtest

import (
	"context"
	"gateway/internal/client/userdata"
	"gateway/internal/router"
	pb "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type assetServer struct {
	pb.UnimplementedAssetServiceServer
}

func (assetServer) GetBalance(_ context.Context, r *pb.BalanceRequest) (*pb.BalanceResponse, error) {
	return &pb.BalanceResponse{PlayerId: r.PlayerId, Gold: 9007199254740993, Ore: 2}, nil
}

func (assetServer) ListInventory(_ context.Context, r *pb.InventoryRequest) (*pb.InventoryResponse, error) {
	v := &pb.InventoryResponse{PlayerId: r.PlayerId}
	if r.Offset == 0 {
		v.Items = []*pb.InventoryItem{{ItemId: "sample", Name: "Sample", Description: "sample", IconKey: "sample-icon", Rarity: 3, Quantity: 12345678901}}
	}
	return v, nil
}

func TestWalletAndLobbyBalance(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) {
		pb.RegisterUserDataServiceServer(s, lobbyServer{})
		pb.RegisterAssetServiceServer(s, assetServer{})
	})
	client, err := userdata.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	jwt := testJWTService(t)
	token, err := jwt.Issue("account")
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHTTPRouter(client, nil, nil, time.Second, jwt, nil, nil)
	request := func(path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s status %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	if text := request("/inventory/list", "{}", 200); !strings.Contains(text, `"itemId":"sample"`) || !strings.Contains(text, `"iconKey":"sample-icon"`) || !strings.Contains(text, `"quantity":12345678901`) || !strings.Contains(text, `"rarity":3`) {
		t.Fatal(text)
	}
	if text := request("/inventory/list", `{"offset":1}`, 200); !strings.Contains(text, `"items":[]`) {
		t.Fatal(text)
	}
	request("/inventory/list", `{"limit":101}`, 400)
	request("/inventory/list", `{"playerId":"234567890123"}`, 400)
	for _, path := range []string{"/wallet/balance", "/lobby/me"} {
		text := request(path, "{}", 200)
		if !strings.Contains(text, `"gold":9007199254740993`) || !strings.Contains(text, `"ore":2`) {
			t.Fatal(text)
		}
		request(path, `{"playerId":"234567890123"}`, 400)
		request(path, `{"gold":1000}`, 400)
	}
}

func (assetServer) ListCosmetics(_ context.Context, r *pb.CosmeticRequest) (*pb.CosmeticResponse, error) {
	res := &pb.CosmeticResponse{PlayerId: r.PlayerId}
	if r.PlayerId == "234567890123" {
		res.Items = []*pb.Cosmetic{{Kind: "card", CosmeticId: 2}}
	}
	return res, nil
}
