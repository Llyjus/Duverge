package server

import (
	"fmt"
	"net"

	"github.com/redis/go-redis/v9"

	authservice "gateway/internal/service/auth"
	connection "gateway/internal/service/tcp/connection"
	"gateway/internal/service/tcp/handler"
)

func TcpServer(
	manager *connection.ConnectionManager,
	redisClient *redis.Client,
	timeouts connection.Timeouts,
	roomDisconnectNotifier connection.RoomDisconnectNotifier,
	tokens *authservice.JWTService,
) {
	tcpListener, err := net.Listen("tcp", ":26527")
	if err != nil {
		panic(err)
	}
	defer tcpListener.Close()

	fmt.Println("[TCP] tcp server is running...")

	for {
		conn, err := tcpListener.Accept()
		if err != nil {
			fmt.Printf("[TCP] error accepting connection: %v\n", err)
			continue
		}

		session := connection.NewSession(conn, timeouts.Write)
		disconnectHandler := connection.NewDisconnectHandler(manager, roomDisconnectNotifier, timeouts.Operation)

		go handler.HandleConnection(
			session,
			manager,
			redisClient,
			timeouts,
			disconnectHandler,
			tokens,
		)
	}
}
