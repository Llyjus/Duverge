package integrationtest

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"gateway/internal/service/auth"
	tcpauth "gateway/internal/service/tcp/auth"
	"gateway/internal/service/tcp/connection"
	"github.com/redis/go-redis/v9"
)

func TestSingleActiveGameConnectionPreservesOtherDeviceSessions(t *testing.T) {
	tokens := testJWTService(t)
	refreshTokens, store := testRefreshManager(t, tokens)
	deviceA, err := refreshTokens.Issue(context.Background(), "account", "device-a")
	if err != nil {
		t.Fatal(err)
	}
	deviceB, err := refreshTokens.Issue(context.Background(), "account", "device-b")
	if err != nil {
		t.Fatal(err)
	}
	connections := connection.NewConnectionManager("gateway-test")
	redisClient := newUnavailableRedisClient()
	t.Cleanup(func() { _ = redisClient.Close() })

	serverA, peerA := net.Pipe()
	t.Cleanup(func() { _ = peerA.Close() })
	sessionA := connection.NewSession(serverA, time.Second)
	if err := authenticateTCPLogin(t, sessionA, connections, redisClient, tokens, store, tokensForSession(t, deviceA.AccessToken.Value, deviceA.SessionID)); err != nil {
		t.Fatal(err)
	}

	serverB, peerB := net.Pipe()
	t.Cleanup(func() { _ = peerB.Close() })
	sessionB := connection.NewSession(serverB, time.Second)
	if err := authenticateTCPLogin(t, sessionB, connections, redisClient, tokens, store, tokensForSession(t, deviceB.AccessToken.Value, deviceB.SessionID)); err != nil {
		t.Fatal(err)
	}
	if got, ok := connections.Get("account"); !ok || got != sessionB {
		t.Fatal("Device B did not take active game-connection ownership")
	}
	if _, err := peerA.Read(make([]byte, 1)); err == nil {
		t.Fatal("Device A socket remained open after Device B took ownership")
	}
	if sessionA.SessionID != deviceA.SessionID || sessionB.SessionID != deviceB.SessionID ||
		sessionA.JWTID == sessionA.SessionID || sessionA.ConnectionID == sessionB.ConnectionID ||
		sessionB.GatewayID != "gateway-test" || sessionB.OwnershipVersion <= sessionA.OwnershipVersion {
		t.Fatalf("connection ownership metadata A=%+v B=%+v", sessionA, sessionB)
	}

	// Replacing the game socket does not revoke either login session.
	refreshedA, err := refreshTokens.Rotate(context.Background(), deviceA.Token)
	if err != nil || refreshedA.SessionID != deviceA.SessionID {
		t.Fatalf("Device A refresh after takeover=(%+v,%v)", refreshedA, err)
	}
	refreshedB, err := refreshTokens.Rotate(context.Background(), deviceB.Token)
	if err != nil || refreshedB.SessionID != deviceB.SessionID {
		t.Fatalf("Device B refresh after takeover=(%+v,%v)", refreshedB, err)
	}

	// Device A can reconnect and take ownership back without revoking Device B.
	serverA2, peerA2 := net.Pipe()
	t.Cleanup(func() { _ = peerA2.Close() })
	sessionA2 := connection.NewSession(serverA2, time.Second)
	if err := authenticateTCPLogin(t, sessionA2, connections, redisClient, tokens, store, tokensForSession(t, deviceA.AccessToken.Value, deviceA.SessionID)); err != nil {
		t.Fatal(err)
	}
	if got, ok := connections.Get("account"); !ok || got != sessionA2 {
		t.Fatal("Device A did not reclaim active ownership on reconnect")
	}
	if _, err := peerB.Read(make([]byte, 1)); err == nil {
		t.Fatal("Device B socket remained open after Device A reconnected")
	}
	connections.Remove("account", sessionB) // delayed disconnect from the replaced connection
	if got, ok := connections.Get("account"); !ok || got != sessionA2 {
		t.Fatal("stale disconnect removed the newer active connection")
	}
	if _, err := refreshTokens.Rotate(context.Background(), refreshedB.RefreshToken.Token); err != nil {
		t.Fatalf("Device B Refresh Token was revoked by connection takeover: %v", err)
	}

	// Logging out non-active B must not disconnect active A.
	revokedB, err := refreshTokens.Revoke(context.Background(), deviceB.Token)
	if err != nil {
		t.Fatal(err)
	}
	if connections.DisconnectSession(revokedB.AccountID, revokedB.SessionID) {
		t.Fatal("logout of non-active Device B disconnected Device A")
	}
	if got, ok := connections.Get("account"); !ok || got != sessionA2 {
		t.Fatal("non-active session logout changed the active owner")
	}
}

func TestTCPAuthenticationResolvesSessionFromAccessTokenJTI(t *testing.T) {
	tokens := testJWTService(t)
	managerTokens, store := testRefreshManager(t, tokens)
	issued, err := managerTokens.Issue(context.Background(), "account", "device")
	if err != nil {
		t.Fatal(err)
	}
	connections := connection.NewConnectionManager("gateway-test")
	redisClient := newUnavailableRedisClient()
	t.Cleanup(func() { _ = redisClient.Close() })
	serverConn, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	session := connection.NewSession(serverConn, time.Second)
	data, _ := json.Marshal(map[string]string{"token": issued.AccessToken.Value})
	if err := authenticateTCPLogin(t, session, connections, redisClient, tokens, store, data); err != nil {
		t.Fatal(err)
	}
	if session.SessionID != issued.SessionID || session.DeviceID != "device" {
		t.Fatalf("JWT jti was not bound to its login session: %+v", session)
	}

	other, err := managerTokens.Issue(context.Background(), "account", "other-device")
	if err != nil {
		t.Fatal(err)
	}
	wrongSessionData := tokensForSession(t, issued.AccessToken.Value, other.SessionID)
	serverConn2, peer2 := net.Pipe()
	t.Cleanup(func() { _ = serverConn2.Close(); _ = peer2.Close() })
	if err := authenticateTCPLogin(t, connection.NewSession(serverConn2, time.Second), connections, redisClient, tokens, store, wrongSessionData); err == nil {
		t.Fatal("an access token was accepted with another device's loginSessionId")
	}
}

func tokensForSession(t *testing.T, accessToken, sessionID string) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]string{"token": accessToken, "loginSessionId": sessionID})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func authenticateTCPLogin(t *testing.T, session *connection.Session, manager *connection.ConnectionManager,
	redisClient *redis.Client, tokens *auth.JWTService,
	store tcpauth.LoginSessionResolver, data []byte,
) error {
	t.Helper()
	// Adaptation kept local to the test: Authenticate also tries to set online
	// status, but that best-effort Redis side effect must not affect JWT identity.
	return tcpauth.Authenticate(session, manager, redisClient, context.Background(), data, tokens, store)
}
