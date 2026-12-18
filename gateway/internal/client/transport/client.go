package transport

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"os"
)

// Dial is replaced only in the integration suite with in-process plaintext fixtures.
var Dial = dial

func dial(address, service string) (*grpc.ClientConn, error) {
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
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("invalid service CA")
	}
	creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{cert}, ServerName: service})
	return grpc.NewClient(address, grpc.WithTransportCredentials(creds))
}
