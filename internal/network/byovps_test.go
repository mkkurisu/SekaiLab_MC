package network

import (
	"bytes"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBYOVPSRelayAuthAndEndToEndForwarding(t *testing.T) {
	// Start local Java TCP echo server
	javaEchoLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer javaEchoLn.Close()
	localJavaPort := javaEchoLn.Addr().(*net.TCPAddr).Port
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

	// Start local Bedrock UDP echo server
	localBedrockConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer localBedrockConn.Close()
	localBedrockPort := localBedrockConn.LocalAddr().(*net.UDPAddr).Port
	go func() {
		buf := make([]byte, 2048)
		for {
			n, rAddr, err := localBedrockConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = localBedrockConn.WriteToUDP(append([]byte("vps-raknet:"), buf[:n]...), rAddr)
		}
	}()

	// Start mock self-hosted VPS relay on ephemeral UDP control port
	relayCtx, cancelRelay := context.WithCancel(context.Background())
	defer cancelRelay()

	readyCh := make(chan string, 1)
	relayErrCh := make(chan error, 1)
	go func() {
		relayErrCh <- RunVPSRelayServer(relayCtx, VPSRelayServerOpts{
			BindHost:    "127.0.0.1",
			ControlPort: 0,
			Secret:      "super-secret-vps-token",
			JavaPort:    0,
			BedrockPort: 0,
			OnReady: func(controlAddr string) {
				readyCh <- controlAddr
			},
		})
	}()

	var controlAddr string
	select {
	case controlAddr = <-readyCh:
	case rErr := <-relayErrCh:
		t.Fatalf("RunVPSRelayServer exited early: %v", rErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for VPS relay ready")
	}

	_, ctrlPortStr, err := net.SplitHostPort(controlAddr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", controlAddr, err)
	}
	ctrlPort, _ := strconv.Atoi(ctrlPortStr)

	bridge := NewVPSBridgeManager()
	defer bridge.Stop()

	// Wrong secret must fail immediately with auth rejection (not timeout)
	if _, err := bridge.Start(VPSBridgeOptions{
		VPSHost:          "127.0.0.1",
		ControlPort:      ctrlPort,
		Secret:           "wrong-secret",
		LocalJavaPort:    localJavaPort,
		LocalBedrockPort: localBedrockPort,
	}); err == nil {
		t.Fatal("expected authentication error for wrong VPS secret")
	} else if strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("wrong secret timed out instead of rejecting HMAC: %v", err)
	}

	// Correct secret connects and binds remote Java TCP + Bedrock UDP listeners on VPS
	st, err := bridge.Start(VPSBridgeOptions{
		VPSHost:          "127.0.0.1",
		ControlPort:      ctrlPort,
		Secret:           "super-secret-vps-token",
		LocalJavaPort:    localJavaPort,
		LocalBedrockPort: localBedrockPort,
	})
	if err != nil {
		t.Fatalf("VPSBridgeManager.Start failed: %v", err)
	}
	if !st.Running || st.JavaAddress == "" || st.BedrockAddress == "" {
		t.Fatalf("unexpected BYOVPS state: %+v", st)
	}

	// Verify Java TCP player connection to VPS public Java address
	jc, err := net.DialTimeout("tcp4", st.JavaAddress, 3*time.Second)
	if err != nil {
		t.Fatalf("dial VPS Java address (%s) failed: %v", st.JavaAddress, err)
	}
	_ = jc.SetDeadline(time.Now().Add(4 * time.Second))
	wantJava := []byte("minecraft-via-byo-vps")
	if _, err := jc.Write(wantJava); err != nil {
		t.Fatal(err)
	}
	if tc, ok := jc.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	gotJava, err := io.ReadAll(jc)
	_ = jc.Close()
	if err != nil || !bytes.Equal(gotJava, wantJava) {
		t.Fatalf("BYO VPS Java roundtrip mismatch: got=%q want=%q err=%v", string(gotJava), string(wantJava), err)
	}

	// Verify Bedrock UDP player traffic to VPS public Bedrock address
	bc, err := net.Dial("udp4", st.BedrockAddress)
	if err != nil {
		t.Fatalf("dial VPS Bedrock address (%s) failed: %v", st.BedrockAddress, err)
	}
	defer bc.Close()
	if _, err := bc.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	_ = bc.SetReadDeadline(time.Now().Add(3 * time.Second))
	udpBuf := make([]byte, 512)
	n, err := bc.Read(udpBuf)
	if err != nil {
		t.Fatalf("BYO VPS Bedrock read failed: %v", err)
	}
	if string(udpBuf[:n]) != "vps-raknet:hello" {
		t.Fatalf("BYO VPS Bedrock mismatch: got=%q want=vps-raknet:hello", string(udpBuf[:n]))
	}
}

func TestBYOVPSQuicConfigKeepAliveAndIdleTimeout(t *testing.T) {
	cfg := byovpsQuicConfig()
	if cfg.KeepAlivePeriod != 5*time.Second || cfg.MaxIdleTimeout != 30*time.Second {
		t.Fatalf("unexpected BYO VPS QUIC timings: keepalive=%v idle=%v", cfg.KeepAlivePeriod, cfg.MaxIdleTimeout)
	}
}
