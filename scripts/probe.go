// Run inside the disposable Gateway container.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"log"
	"net"
	"os"
	"time"
)

func main() {
	roots := x509.NewCertPool()
	pem, err := os.ReadFile("/run/service/ca.pem")
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		log.Fatal("missing CA")
	}
	pair, err := tls.LoadX509KeyPair("/run/service/cert.pem", "/run/service/key.pem")
	if err != nil {
		log.Fatal(err)
	}
	for _, addr := range []string{"room:26528", "game:26529", "userdata:26529"} {
		// TLS 1.2 reports a rejected client certificate during Dial, before any reads.
		cfg := &tls.Config{RootCAs: roots, MaxVersion: tls.VersionTLS12, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2"}}
		d := &net.Dialer{Timeout: 3 * time.Second}
		if c, err := tls.DialWithDialer(d, "tcp", addr, cfg); err == nil {
			c.Close()
			log.Fatal("anonymous TLS accepted ", addr)
		}
		cfg.Certificates = []tls.Certificate{pair}
		c, err := tls.DialWithDialer(d, "tcp", addr, cfg)
		if err != nil {
			log.Fatal(addr, err)
		}
		c.Close()
		log.Print("PASS mTLS ", addr)
	}
}
