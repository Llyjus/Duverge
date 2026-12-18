package integrationtest

import (
	"gateway/internal/client/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"os"
)

func init() {
	secure := transport.Dial
	transport.Dial = func(address, service string) (*grpc.ClientConn, error) {
		if service == "game" && address == os.Getenv("TEST_TLS_GAME") {
			return secure(address, service)
		}
		return grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}
}
