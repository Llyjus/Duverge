package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"google.golang.org/grpc/credentials"
	"net"
	"net/http"
	"os"
	"os/signal"
	"room/internal/operation"
	"syscall"
	"time"

	"room/internal/client"
	"room/internal/server"
	pb "room/proto/gen"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
)

func main() {
	// Redis
	redisClient := client.NewClient()
	defer redisClient.Close()

	if err := redisClient.Ping(context.Background()).Err(); err != nil {
		fmt.Println("Error connecting to Redis:", err)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if raw := os.Getenv("ROOM_ORPHAN_GRACE"); raw != "" {
		grace, err := time.ParseDuration(raw)
		if err != nil || grace < time.Second {
			panic("ROOM_ORPHAN_GRACE must be at least 1s")
		}
		go operation.WatchOrphans(ctx, redisClient, grace)
	}
	// gRPC listener
	listener, err := net.Listen("tcp", ":26529")
	if err != nil {
		fmt.Println("Error creating listener:", err)
		return
	}
	defer listener.Close()

	// Register metrics endpoint.
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())

	go func() {
		fmt.Println("Room metrics server running on :9091")

		if err := http.ListenAndServe(":9091", mux); err != nil {
			fmt.Println("Metrics server failed:", err)
		}
	}()

	// gRPC server
	creds, err := gatewayCredentials()
	if err != nil {
		panic(err)
	}
	grpcServer := grpc.NewServer(grpc.Creds(creds))

	// Room RPC server
	roomServer := server.NewRoomServer(redisClient)

	// Register RoomService
	pb.RegisterRoomServiceServer(grpcServer, roomServer)

	// Start server
	go func() {
		fmt.Println("Room gRPC server running on :26529")

		if err := grpcServer.Serve(listener); err != nil {
			fmt.Println("gRPC server failed:", err)
		}
	}()

	// Wait for shutdown signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	<-quit
	cancel()

	fmt.Println("Shutting down Room server...")

	grpcServer.GracefulStop()

	fmt.Println("Room server stopped")
}

func gatewayCredentials() (credentials.TransportCredentials, error) {
	dir := os.Getenv("SERVICE_TLS_DIR")
	if dir == "" {
		dir = "/run/service"
	}
	cert, err := tls.LoadX509KeyPair(dir+"/cert.pem", dir+"/key.pem")
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(dir + "/ca.pem")
	if err != nil {
		return nil, err
	}
	clients := x509.NewCertPool()
	if !clients.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("invalid Gateway CA")
	}
	return credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, ClientCAs: clients, ClientAuth: tls.RequireAndVerifyClientCert, Certificates: []tls.Certificate{cert}}), nil
}
