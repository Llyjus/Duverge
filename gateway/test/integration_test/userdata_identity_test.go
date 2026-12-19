package integrationtest

import (
	"context"
	userdataclient "gateway/internal/client/userdata"
	pb "gateway/proto/userdata/gen"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
)

type identityServer struct {
	pb.UnimplementedUserDataServiceServer
}

func (identityServer) ResolvePlayerId(_ context.Context, r *pb.PlayerIdRequest) (*pb.PlayerIdResponse, error) {
	if r.GetAccountId() == "missing" {
		return nil, status.Error(codes.NotFound, "missing")
	}
	return &pb.PlayerIdResponse{PlayerId: "123456789012", AccountId: "test-account"}, nil
}
func TestUserDataIdentity(t *testing.T) {
	addr := startGRPCServer(t, func(s *grpc.Server) { pb.RegisterUserDataServiceServer(s, identityServer{}) })
	c, err := userdataclient.NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	ctx := context.Background()
	id, err := c.ResolvePlayerID(ctx, "test-account")
	if err != nil || id != "123456789012" {
		t.Fatalf("lookup: %q, %v", id, err)
	}
	account, err := c.ResolveAccountID(ctx, id)
	if err != nil || account != "test-account" {
		t.Fatalf("reverse: %q, %v", account, err)
	}
	if _, err = c.ResolvePlayerID(ctx, "missing"); status.Code(err) != codes.NotFound {
		t.Fatalf("missing: %v", err)
	}
	if _, err = c.ResolvePlayerID(ctx, "wrong"); err == nil {
		t.Fatal("accepted different account")
	}
	if _, err = c.ResolveAccountID(ctx, "223456789012"); err == nil {
		t.Fatal("accepted different ID")
	}
}
