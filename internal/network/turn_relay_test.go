package network

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

type mockTURNAllocation struct {
	clientAddr *net.UDPAddr
	relayAddr  *net.UDPAddr
	perms      map[string]bool
}

type mockTURNServer struct {
	conn       *net.UDPConn
	addr       string
	username   string
	password   string
	realm      string
	nonce      string
	mu         sync.Mutex
	allocs     map[string]*mockTURNAllocation // keyed by clientAddr.String()
	byRelay    map[string]*mockTURNAllocation // keyed by relayAddr.String()
	nextPort   int
	authChecks int
}

func startMockTURNServer(t *testing.T, user, pass string) *mockTURNServer {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("mock turn listen: %v", err)
	}
	srv := &mockTURNServer{
		conn:     conn,
		addr:     conn.LocalAddr().String(),
		username: user,
		password: pass,
		realm:    "sekailab.test",
		nonce:    "testnonce-1234",
		allocs:   make(map[string]*mockTURNAllocation),
		byRelay:  make(map[string]*mockTURNAllocation),
		nextPort: 45000,
	}
	go srv.serve()
	t.Cleanup(func() { _ = conn.Close() })
	return srv
}

func (s *mockTURNServer) verifyMessageIntegrity(pkt []byte) bool {
	if len(pkt) < 20 {
		return false
	}
	attrs := parseSTUNAttrs(pkt)
	rawUser := string(attrs[turnAttrUsername])
	rawRealm := string(attrs[turnAttrRealm])
	rawNonce := string(attrs[turnAttrNonce])
	integrity := attrs[turnAttrMessageIntegrity]
	if rawUser != s.username || rawRealm != s.realm || rawNonce != s.nonce || len(integrity) != 20 {
		return false
	}

	// Scan attributes to locate the exact byte offset of MESSAGE-INTEGRITY for RFC 5389 length adjustment.
	pos := 20
	for pos+4 <= len(pkt) {
		aType := binary.BigEndian.Uint16(pkt[pos : pos+2])
		aLen := int(binary.BigEndian.Uint16(pkt[pos+2 : pos+4]))
		padded := (aLen + 3) &^ 3
		if aType == turnAttrMessageIntegrity {
			// Compute HMAC-SHA1 over packet truncated cleanly before MESSAGE-INTEGRITY with adjusted length.
			signedCopy := make([]byte, pos)
			copy(signedCopy, pkt[:pos])
			binary.BigEndian.PutUint16(signedCopy[2:4], uint16(pos-20+24))
			key := md5.Sum([]byte(s.username + ":" + s.realm + ":" + s.password))
			mac := hmac.New(sha1.New, key[:])
			mac.Write(signedCopy)
			return hmac.Equal(mac.Sum(nil), integrity)
		}
		pos += 4 + padded
	}
	return false
}

func (s *mockTURNServer) sendAuthError(clientAddr *net.UDPAddr, reqType uint16, txID [12]byte, code int) {
	errType := uint16(turnMsgAllocateErr)
	if reqType == turnMsgCreatePermReq {
		errType = turnMsgCreatePermErr
	} else if reqType == turnMsgRefreshReq {
		errType = turnMsgRefreshErr
	}
	errVal := []byte{0, 0, byte(code / 100), byte(code % 100)}
	pkt := encodeSTUNMessage(errType, txID, []turnRawAttr{
		{typ: turnAttrErrorCode, val: errVal},
		{typ: turnAttrRealm, val: []byte(s.realm)},
		{typ: turnAttrNonce, val: []byte(s.nonce)},
	})
	_, _ = s.conn.WriteToUDP(pkt, clientAddr)
}

func (s *mockTURNServer) serve() {
	buf := make([]byte, 8192)
	for {
		n, clientAddr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < 20 {
			continue
		}
		pkt := append([]byte(nil), buf[:n]...)
		if binary.BigEndian.Uint32(pkt[4:8]) != turnMagicCookie {
			continue
		}
		msgType := binary.BigEndian.Uint16(pkt[0:2])
		var txID [12]byte
		copy(txID[:], pkt[8:20])
		attrs := parseSTUNAttrs(pkt)

		switch msgType {
		case turnMsgAllocateReq:
			if len(attrs[turnAttrMessageIntegrity]) == 0 {
				s.sendAuthError(clientAddr, msgType, txID, 401)
				continue
			}
			if !s.verifyMessageIntegrity(pkt) {
				s.sendAuthError(clientAddr, msgType, txID, 401)
				continue
			}
			s.mu.Lock()
			s.authChecks++
			alloc, ok := s.allocs[clientAddr.String()]
			if !ok {
				s.nextPort++
				relayAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: s.nextPort}
				alloc = &mockTURNAllocation{
					clientAddr: clientAddr,
					relayAddr:  relayAddr,
					perms:      make(map[string]bool),
				}
				s.allocs[clientAddr.String()] = alloc
				s.byRelay[relayAddr.String()] = alloc
			}
			s.mu.Unlock()

			resp := encodeSTUNMessage(turnMsgAllocateResp, txID, []turnRawAttr{
				{typ: turnAttrXorRelayedAddr, val: encodeXorAddrAttr(alloc.relayAddr, txID)},
				{typ: turnAttrLifetime, val: uint32Bytes(600)},
			})
			_, _ = s.conn.WriteToUDP(resp, clientAddr)

		case turnMsgCreatePermReq:
			if !s.verifyMessageIntegrity(pkt) {
				s.sendAuthError(clientAddr, msgType, txID, 401)
				continue
			}
			peerAddr, err := parseXorAddrAttr(attrs[turnAttrXorPeerAddr], txID)
			if err != nil {
				s.sendAuthError(clientAddr, msgType, txID, 400)
				continue
			}
			s.mu.Lock()
			if alloc := s.allocs[clientAddr.String()]; alloc != nil {
				alloc.perms[peerAddr.IP.String()] = true
			}
			s.mu.Unlock()
			resp := encodeSTUNMessage(turnMsgCreatePermResp, txID, nil)
			_, _ = s.conn.WriteToUDP(resp, clientAddr)

		case turnMsgRefreshReq:
			if !s.verifyMessageIntegrity(pkt) {
				s.sendAuthError(clientAddr, msgType, txID, 401)
				continue
			}
			resp := encodeSTUNMessage(turnMsgRefreshResp, txID, []turnRawAttr{
				{typ: turnAttrLifetime, val: uint32Bytes(600)},
			})
			_, _ = s.conn.WriteToUDP(resp, clientAddr)

		case turnMsgSendIndication:
			peerAddr, err := parseXorAddrAttr(attrs[turnAttrXorPeerAddr], txID)
			payload := attrs[turnAttrData]
			if err != nil || len(payload) == 0 {
				continue
			}
			s.mu.Lock()
			senderAlloc := s.allocs[clientAddr.String()]
			targetAlloc := s.byRelay[peerAddr.String()]
			permitted := senderAlloc != nil && targetAlloc != nil && senderAlloc.perms[peerAddr.IP.String()]
			s.mu.Unlock()
			if !permitted {
				continue
			}
			var indTx [12]byte
			copy(indTx[:], txID[:])
			ind := encodeSTUNMessage(turnMsgDataIndication, indTx, []turnRawAttr{
				{typ: turnAttrXorPeerAddr, val: encodeXorAddrAttr(senderAlloc.relayAddr, indTx)},
				{typ: turnAttrData, val: payload},
			})
			_, _ = s.conn.WriteToUDP(ind, targetAlloc.clientAddr)
		}
	}
}

func TestTURNRelayMockAllocateAuthPermissionAndRelay(t *testing.T) {
	srv := startMockTURNServer(t, "turnuser", "turnsecret")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Wrong credentials must fail with 401.
	_, err := DialTURNRelay(ctx, TURNServerConfig{
		Addr:       srv.addr,
		Username:   "turnuser",
		Credential: "wrongpass",
	})
	if err == nil {
		t.Fatal("expected authentication error with wrong password, got nil")
	}

	connA, err := DialTURNRelay(ctx, TURNServerConfig{
		Addr:       srv.addr,
		Username:   "turnuser",
		Credential: "turnsecret",
		Label:      "MockA",
	})
	if err != nil {
		t.Fatalf("DialTURNRelay A failed: %v", err)
	}
	defer connA.Close()

	connB, err := DialTURNRelay(ctx, TURNServerConfig{
		Addr:       srv.addr,
		Username:   "turnuser",
		Credential: "turnsecret",
		Label:      "MockB",
	})
	if err != nil {
		t.Fatalf("DialTURNRelay B failed: %v", err)
	}
	defer connB.Close()

	if err := connA.CreatePermission(ctx, connB.RelayAddr().String()); err != nil {
		t.Fatalf("CreatePermission A->B failed: %v", err)
	}
	if err := connB.CreatePermission(ctx, connA.RelayAddr().String()); err != nil {
		t.Fatalf("CreatePermission B->A failed: %v", err)
	}

	if _, err := connA.WriteTo([]byte("hello-turn"), connB.RelayAddr()); err != nil {
		t.Fatalf("connA.WriteTo failed: %v", err)
	}
	_ = connB.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	n, from, err := connB.ReadFrom(buf)
	if err != nil {
		t.Fatalf("connB.ReadFrom failed: %v", err)
	}
	if string(buf[:n]) != "hello-turn" {
		t.Fatalf("unexpected TURN payload: got %q want hello-turn", string(buf[:n]))
	}
	if from.String() != connA.RelayAddr().String() {
		t.Fatalf("unexpected peer address: got %s want %s", from.String(), connA.RelayAddr().String())
	}
}

func TestP2PEndToEndOverTURNRelayFallback(t *testing.T) {
	srv := startMockTURNServer(t, "relayuser", "relaypass")
	turnList := []TURNServerConfig{
		{Addr: srv.addr, Username: "relayuser", Credential: "relaypass", Label: "MockTURN"},
	}

	// Start local Java TCP echo server.
	javaEchoLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer javaEchoLn.Close()
	javaPort := javaEchoLn.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := javaEchoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Start local Bedrock UDP echo server.
	bedrockConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer bedrockConn.Close()
	bedrockPort := bedrockConn.LocalAddr().(*net.UDPAddr).Port
	go func() {
		buf := make([]byte, 2048)
		for {
			n, rAddr, err := bedrockConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			reply := append([]byte("turn-raknet:"), buf[:n]...)
			_, _ = bedrockConn.WriteToUDP(reply, rAddr)
		}
	}()

	bus := newInMemorySignalBus()
	hostMgr := NewP2PManager()
	joinMgr := NewP2PManager()
	defer hostMgr.Stop()
	defer joinMgr.Stop()

	hostState, err := hostMgr.StartHost(P2PHostOptions{
		LocalJavaPort:    javaPort,
		LocalBedrockPort: bedrockPort,
		WantJava:         true,
		WantBedrock:      true,
		TURNServers:      turnList,
		bus:              bus,
		disableSTUN:      true,
	})
	if err != nil {
		t.Fatalf("StartHost failed: %v", err)
	}

	joinState, err := joinMgr.StartJoin(P2PJoinOptions{
		RoomCode:            hostState.RoomCode,
		PeerName:            "MobileCGNATPeer",
		TURNServers:         turnList,
		bus:                 bus,
		disableSTUN:         true,
		disableLANBroadcast: true,
		forceTURNRelay:      true,
	})
	if err != nil {
		t.Fatalf("StartJoin over TURN failed: %v", err)
	}
	if joinState.TransportMode != "turn-relay" || joinState.RelayServer != "MockTURN" {
		t.Fatalf("expected turn-relay transport mode with MockTURN, got mode=%q server=%q", joinState.TransportMode, joinState.RelayServer)
	}

	// Verify Java TCP forwarding over TURN relay.
	jc, err := net.DialTimeout("tcp4", joinState.LocalJavaAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial local java proxy failed: %v", err)
	}
	_ = jc.SetDeadline(time.Now().Add(4 * time.Second))
	want := []byte("hello-over-cgnat-turn-relay")
	if _, err := jc.Write(want); err != nil {
		t.Fatal(err)
	}
	if tc, ok := jc.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	got, err := io.ReadAll(jc)
	_ = jc.Close()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("Java over TURN mismatch: got=%q want=%q err=%v", string(got), string(want), err)
	}

	// Verify Bedrock UDP forwarding over TURN relay.
	bc, err := net.Dial("udp4", joinState.LocalBedrockAddr)
	if err != nil {
		t.Fatalf("dial local bedrock proxy failed: %v", err)
	}
	defer bc.Close()
	if _, err := bc.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	_ = bc.SetReadDeadline(time.Now().Add(3 * time.Second))
	udpBuf := make([]byte, 512)
	n, err := bc.Read(udpBuf)
	if err != nil {
		t.Fatalf("Bedrock over TURN read failed: %v", err)
	}
	if string(udpBuf[:n]) != "turn-raknet:ping" {
		t.Fatalf("Bedrock over TURN mismatch: got=%q want=turn-raknet:ping", string(udpBuf[:n]))
	}
}

func TestFetchCloudflareAndResolveTURNConfigs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, "/v1/turn/keys/tok123/credentials/generate-ice-servers") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer secret-api-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"iceServers": []map[string]any{
				{
					"urls": []string{
						"stun:stun.cloudflare.com:3478",
						"turn:turn.cloudflare.com:3478?transport=udp",
						"turn:turn.cloudflare.com:3478?transport=tcp",
						"turns:turn.cloudflare.com:5349?transport=tcp",
					},
					"username":   "cf-user",
					"credential": "cf-pass",
				},
			},
		})
	}))
	defer ts.Close()

	origBase := cloudflareTURNAPIBase
	cloudflareTURNAPIBase = ts.URL
	defer func() { cloudflareTURNAPIBase = origBase }()

	cfg := models.AppConfig{
		CloudflareTurnTokenID:  "tok123",
		CloudflareTurnAPIToken: "secret-api-token",
		P2PTurnURL:             "turn:my-coturn.example.org",
		P2PTurnUser:            "custom-u",
		P2PTurnPass:            "custom-p",
	}

	resolved := ResolveTURNConfigs(context.Background(), cfg)
	if len(resolved) < 4 {
		t.Fatalf("expected at least 4 TURN entries (CF + Custom + OpenRelay), got %d: %+v", len(resolved), resolved)
	}
	if resolved[0].Addr != "turn.cloudflare.com:3478" || resolved[0].Username != "cf-user" {
		t.Fatalf("expected Cloudflare UDP TURN first, got %+v", resolved[0])
	}
	if resolved[1].Addr != "my-coturn.example.org:3478" || resolved[1].Username != "custom-u" {
		t.Fatalf("expected Custom TURN with default port 3478 second, got %+v", resolved[1])
	}
	if resolved[2].Addr != "openrelay.metered.ca:80" {
		t.Fatalf("expected OpenRelay fallback third, got %+v", resolved[2])
	}
	for _, item := range resolved {
		if strings.Contains(item.Addr, "5349") || strings.Contains(item.Addr, "stun") {
			t.Fatalf("unexpected non-UDP-TURN address included: %+v", item)
		}
	}
	if !cfg.TURNRelayEnabled() {
		t.Fatal("expected TURNRelayEnabled() default true")
	}
	disabled := false
	cfg.P2PTurnEnabled = &disabled
	if cfg.TURNRelayEnabled() {
		t.Fatal("expected TURNRelayEnabled() false when pointer is false")
	}
	_ = fmt.Sprintf("verified %d turn entries", len(resolved))
}
