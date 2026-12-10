package network

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/quic-go/quic-go"
)

const (
	byovpsALPN            = "sekailab-vps-v1"
	byovpsDefaultCtrlPort = 25590
	byovpsStreamJavaTCP   = byte(0x01)
	byovpsStreamBedrock   = byte(0x02)
	byovpsFlagWantJava    = byte(0x01)
	byovpsFlagWantBedrock = byte(0x02)
	byovpsCtrlPing        = byte(0x01)
	byovpsCtrlPong        = byte(0x02)
)

// VPSRelayServerOpts configures the self-hosted QUIC reverse relay server (--relay).
type VPSRelayServerOpts struct {
	BindHost    string
	ControlPort int
	Secret      string
	JavaPort    int
	BedrockPort int
	OnReady     func(controlAddr string)
}

// VPSBridgeOptions configures the Minecraft host client connecting out to a user's VPS.
type VPSBridgeOptions struct {
	VPSHost           string
	ControlPort       int
	Secret            string
	LocalJavaPort     int
	LocalBedrockPort  int
	RemoteJavaPort    int
	RemoteBedrockPort int
}

// VPSBridgeManager manages the host-side outbound QUIC reverse tunnel to a BYO VPS.
type VPSBridgeManager struct {
	mu      sync.Mutex
	state   models.BYOVPSState
	opts    VPSBridgeOptions
	cancel  context.CancelFunc
	stopSeq uint64
}

func NewVPSBridgeManager() *VPSBridgeManager {
	return &VPSBridgeManager{}
}

func (m *VPSBridgeManager) Status() models.BYOVPSState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *VPSBridgeManager) failLocked(host string, ctrlPort int, err error) (models.BYOVPSState, error) {
	m.state = models.BYOVPSState{
		Running:     false,
		VPSHost:     host,
		ControlPort: ctrlPort,
		LastError:   err.Error(),
	}
	return m.state, err
}

func computeBYOVPSHMAC(secret, prefix string, nonce []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("sekailab-vps-auth-v1:" + prefix + ":"))
	mac.Write(nonce)
	return mac.Sum(nil)
}

func byovpsQuicConfig() *quic.Config {
	return &quic.Config{
		EnableDatagrams:            true,
		KeepAlivePeriod:            5 * time.Second,
		MaxIdleTimeout:             30 * time.Second,
		MaxIncomingStreams:         256,
		MaxIncomingUniStreams:      32,
		HandshakeIdleTimeout:       10 * time.Second,
		DisablePathMTUDiscovery:    false,
	}
}

func pipeBYOVPSStream(qs *quic.Stream, tc net.Conn) {
	tuneTCPConn(tc)
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		bufPtr := copyBufPool.Get().(*[]byte)
		_, _ = io.CopyBuffer(tc, qs, *bufPtr)
		copyBufPool.Put(bufPtr)
		if tcpC, ok := tc.(*net.TCPConn); ok {
			_ = tcpC.CloseWrite()
		} else {
			_ = tc.Close()
		}
	}()

	go func() {
		defer wg.Done()
		bufPtr := copyBufPool.Get().(*[]byte)
		_, _ = io.CopyBuffer(qs, tc, *bufPtr)
		copyBufPool.Put(bufPtr)
		_ = qs.Close()
	}()

	wg.Wait()
	_ = qs.Close()
	_ = tc.Close()
}

type vpsActiveSession struct {
	cancel   context.CancelFunc
	closedCh chan struct{}
}

// RunVPSRelayServer starts a self-hosted QUIC reverse-tunnel relay on a VPS until ctx is canceled.
func RunVPSRelayServer(ctx context.Context, opts VPSRelayServerOpts) error {
	secret := strings.TrimSpace(opts.Secret)
	if secret == "" {
		return errors.New("BYO VPS relay secret bos olamaz")
	}
	bindHost := strings.TrimSpace(opts.BindHost)
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	ctrlPort := opts.ControlPort
	if ctrlPort < 0 {
		ctrlPort = byovpsDefaultCtrlPort
	}

	tlsCfg, _, err := generateEphemeralP2PTLS()
	if err != nil {
		return fmt.Errorf("VPS TLS sertifikasi olusturulamadi: %w", err)
	}
	tlsCfg = tlsCfg.Clone()
	tlsCfg.NextProtos = []string{byovpsALPN}

	listenAddr := net.JoinHostPort(bindHost, strconv.Itoa(ctrlPort))
	udpAddr, err := net.ResolveUDPAddr("udp", listenAddr)
	if err != nil {
		return fmt.Errorf("VPS UDP dinleme adresi gecersiz: %w", err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return fmt.Errorf("VPS UDP kontrol portu acilamadi (%s): %w", listenAddr, err)
	}
	defer udpConn.Close()

	tr := &quic.Transport{Conn: udpConn}
	defer tr.Close()

	ln, err := tr.Listen(tlsCfg, byovpsQuicConfig())
	if err != nil {
		return fmt.Errorf("VPS QUIC sunucusu baslatilamadi: %w", err)
	}
	defer ln.Close()

	if opts.OnReady != nil {
		opts.OnReady(udpConn.LocalAddr().String())
	}

	var sessMu sync.Mutex
	var activeSess *vpsActiveSession

	closeCurrent := func() {
		sessMu.Lock()
		prev := activeSess
		activeSess = nil
		sessMu.Unlock()
		if prev != nil {
			prev.cancel()
			<-prev.closedCh
		}
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
		closeCurrent()
	}()

	for {
		qConn, err := ln.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go handleVPSRelayClient(ctx, qConn, opts, bindHost, secret, &sessMu, &activeSess)
	}
}

func handleVPSRelayClient(
	rootCtx context.Context,
	qConn *quic.Conn,
	opts VPSRelayServerOpts,
	bindHost string,
	secret string,
	sessMu *sync.Mutex,
	activeSess **vpsActiveSession,
) {
	hsCtx, cancelHs := context.WithTimeout(rootCtx, 10*time.Second)
	ctrlStream, err := qConn.AcceptStream(hsCtx)
	cancelHs()
	if err != nil {
		_ = qConn.CloseWithError(1, "control stream failed")
		return
	}

	var hello [1]byte
	_ = ctrlStream.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(ctrlStream, hello[:]); err != nil || hello[0] != 0x01 {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(1, "invalid control hello")
		return
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(2, "nonce error")
		return
	}
	if _, err := ctrlStream.Write(nonce[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(3, "nonce write error")
		return
	}

	// Client sends: [32B clientHMAC][2B wantJavaPort][2B wantBedrockPort][1B flags]
	var authReq [37]byte
	_ = ctrlStream.SetReadDeadline(time.Now().Add(8 * time.Second))
	if _, err := io.ReadFull(ctrlStream, authReq[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(4, "auth read error")
		return
	}
	_ = ctrlStream.SetReadDeadline(time.Time{})

	expectedClientMAC := computeBYOVPSHMAC(secret, "client", nonce[:])
	if !hmac.Equal(authReq[:32], expectedClientMAC) {
		_, _ = ctrlStream.Write([]byte{0x00})
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(403, "invalid relay secret")
		return
	}

	reqJavaPort := int(binary.BigEndian.Uint16(authReq[32:34]))
	reqBedrockPort := int(binary.BigEndian.Uint16(authReq[34:36]))
	flags := authReq[36]
	wantJava := (flags & byovpsFlagWantJava) != 0
	wantBedrock := (flags & byovpsFlagWantBedrock) != 0

	// Tear down any older tunnel session before opening public ports so rebinds never collide.
	sessMu.Lock()
	prev := *activeSess
	*activeSess = nil
	sessMu.Unlock()
	if prev != nil {
		prev.cancel()
		<-prev.closedCh
	}

	sessCtx, cancelSess := context.WithCancel(rootCtx)
	closedCh := make(chan struct{})
	curSess := &vpsActiveSession{cancel: cancelSess, closedCh: closedCh}

	sessMu.Lock()
	if rootCtx.Err() != nil {
		sessMu.Unlock()
		cancelSess()
		close(closedCh)
		_ = qConn.CloseWithError(0, "shutting down")
		return
	}
	*activeSess = curSess
	sessMu.Unlock()

	var javaLn net.Listener
	boundJavaPort := 0
	if wantJava {
		targetPort := reqJavaPort
		if targetPort <= 0 {
			targetPort = opts.JavaPort
		}
		if targetPort < 0 {
			targetPort = 0
		}
		var lErr error
		javaLn, lErr = net.Listen("tcp", net.JoinHostPort(bindHost, strconv.Itoa(targetPort)))
		if lErr != nil {
			_, _ = ctrlStream.Write([]byte{0x00})
			_ = ctrlStream.Close()
			_ = qConn.CloseWithError(500, lErr.Error())
			sessMu.Lock()
			if *activeSess == curSess {
				*activeSess = nil
			}
			sessMu.Unlock()
			cancelSess()
			close(closedCh)
			return
		}
		boundJavaPort = javaLn.Addr().(*net.TCPAddr).Port
	}

	var bedrockConn *net.UDPConn
	boundBedrockPort := 0
	if wantBedrock {
		targetPort := reqBedrockPort
		if targetPort <= 0 {
			targetPort = opts.BedrockPort
		}
		if targetPort < 0 {
			targetPort = 0
		}
		ua, uErr := net.ResolveUDPAddr("udp", net.JoinHostPort(bindHost, strconv.Itoa(targetPort)))
		if uErr == nil {
			bedrockConn, uErr = net.ListenUDP("udp", ua)
		}
		if uErr != nil {
			if javaLn != nil {
				_ = javaLn.Close()
			}
			_, _ = ctrlStream.Write([]byte{0x00})
			_ = ctrlStream.Close()
			_ = qConn.CloseWithError(500, uErr.Error())
			sessMu.Lock()
			if *activeSess == curSess {
				*activeSess = nil
			}
			sessMu.Unlock()
			cancelSess()
			close(closedCh)
			return
		}
		boundBedrockPort = bedrockConn.LocalAddr().(*net.UDPAddr).Port
	}

	// Send success reply: [0x01][32B serverHMAC][2B boundJavaPort][2B boundBedrockPort]
	var authResp [37]byte
	authResp[0] = 0x01
	copy(authResp[1:33], computeBYOVPSHMAC(secret, "server", nonce[:]))
	binary.BigEndian.PutUint16(authResp[33:35], uint16(boundJavaPort))
	binary.BigEndian.PutUint16(authResp[35:37], uint16(boundBedrockPort))
	if _, err := ctrlStream.Write(authResp[:]); err != nil {
		if javaLn != nil {
			_ = javaLn.Close()
		}
		if bedrockConn != nil {
			_ = bedrockConn.Close()
		}
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(5, "auth ack failed")
		sessMu.Lock()
		if *activeSess == curSess {
			*activeSess = nil
		}
		sessMu.Unlock()
		cancelSess()
		close(closedCh)
		return
	}

	log.Printf("[BYO VPS] Tunnel authorized from %s (Java:%d Bedrock:%d)", qConn.RemoteAddr(), boundJavaPort, boundBedrockPort)

	var pubWG sync.WaitGroup
	if javaLn != nil {
		pubWG.Add(1)
		go func() {
			defer pubWG.Done()
			for {
				c, err := javaLn.Accept()
				if err != nil {
					return
				}
				tuneTCPConn(c)
				go func(playerConn net.Conn) {
					qs, err := qConn.OpenStreamSync(sessCtx)
					if err != nil {
						_ = playerConn.Close()
						return
					}
					if _, err := qs.Write([]byte{byovpsStreamJavaTCP}); err != nil {
						_ = qs.Close()
						_ = playerConn.Close()
						return
					}
					pipeBYOVPSStream(qs, playerConn)
				}(c)
			}
		}()
	}

	var bedrockFallbackMu sync.Mutex
	var bedrockFallback *quic.Stream
	getBedrockFallback := func() *quic.Stream {
		bedrockFallbackMu.Lock()
		defer bedrockFallbackMu.Unlock()
		if bedrockFallback != nil {
			return bedrockFallback
		}
		qs, err := qConn.OpenStreamSync(sessCtx)
		if err != nil {
			return nil
		}
		if _, err := qs.Write([]byte{byovpsStreamBedrock}); err != nil {
			_ = qs.Close()
			return nil
		}
		bedrockFallback = qs
		go func() {
			for {
				sid, payload, rErr := readBedrockFallbackFrame(qs)
				if rErr != nil {
					return
				}
				_ = sid
				_ = payload
			}
		}()
		return qs
	}

	if bedrockConn != nil {
		table := newBYOVPSBedrockTable()
		pubWG.Add(1)
		go func() {
			defer pubWG.Done()
			buf := make([]byte, 4096)
			for {
				n, rAddr, err := bedrockConn.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if n <= 0 {
					continue
				}
				sid := table.assign(rAddr)
				pkt := make([]byte, 3+n)
				pkt[0] = byovpsStreamBedrock
				binary.BigEndian.PutUint16(pkt[1:3], sid)
				copy(pkt[3:], buf[:n])
				if err := qConn.SendDatagram(pkt); err != nil {
					var tooLarge *quic.DatagramTooLargeError
					if errors.As(err, &tooLarge) {
						if fb := getBedrockFallback(); fb != nil {
							_ = writeBedrockFallbackFrame(fb, sid, buf[:n])
						}
					}
				}
			}
		}()

		// Pump QUIC datagrams from Minecraft host back out to the public UDP player socket.
		pubWG.Add(1)
		go func() {
			defer pubWG.Done()
			for {
				pkt, err := qConn.ReceiveDatagram(sessCtx)
				if err != nil {
					return
				}
				if len(pkt) < 4 || pkt[0] != byovpsStreamBedrock {
					continue
				}
				sid := binary.BigEndian.Uint16(pkt[1:3])
				if target := table.lookup(sid); target != nil {
					_, _ = bedrockConn.WriteToUDP(pkt[3:], target)
				}
			}
		}()

		// Also accept fallback Bedrock UDP streams initiated from the client side.
		pubWG.Add(1)
		go func() {
			defer pubWG.Done()
			for {
				qs, err := qConn.AcceptStream(sessCtx)
				if err != nil {
					return
				}
				var hdr [1]byte
				if _, err := io.ReadFull(qs, hdr[:]); err != nil || hdr[0] != byovpsStreamBedrock {
					_ = qs.Close()
					continue
				}
				go func(stream *quic.Stream) {
					defer stream.Close()
					for {
						sid, payload, rErr := readBedrockFallbackFrame(stream)
						if rErr != nil {
							return
						}
						if target := table.lookup(sid); target != nil {
							_, _ = bedrockConn.WriteToUDP(payload, target)
						}
					}
				}(qs)
			}
		}()
	}

	// Wait for control stream ping/pong or session cancel.
	ctrlDone := make(chan struct{})
	go func() {
		defer close(ctrlDone)
		var pingBuf [9]byte
		for {
			if _, err := io.ReadFull(ctrlStream, pingBuf[:]); err != nil {
				return
			}
			if pingBuf[0] == byovpsCtrlPing {
				pingBuf[0] = byovpsCtrlPong
				if _, err := ctrlStream.Write(pingBuf[:]); err != nil {
					return
				}
			}
		}
	}()

	select {
	case <-sessCtx.Done():
	case <-ctrlDone:
		cancelSess()
	case <-qConn.Context().Done():
		cancelSess()
	}

	if javaLn != nil {
		_ = javaLn.Close()
	}
	if bedrockConn != nil {
		_ = bedrockConn.Close()
	}
	_ = ctrlStream.Close()
	_ = qConn.CloseWithError(0, "session closed")
	pubWG.Wait()

	sessMu.Lock()
	if *activeSess == curSess {
		*activeSess = nil
	}
	sessMu.Unlock()
	close(closedCh)
}

type byovpsBedrockTable struct {
	mu     sync.RWMutex
	nextID atomic.Uint32
	byAddr map[string]uint16
	bySID  map[uint16]*net.UDPAddr
}

func newBYOVPSBedrockTable() *byovpsBedrockTable {
	t := &byovpsBedrockTable{
		byAddr: make(map[string]uint16),
		bySID:  make(map[uint16]*net.UDPAddr),
	}
	t.nextID.Store(1)
	return t
}

func (t *byovpsBedrockTable) assign(addr *net.UDPAddr) uint16 {
	key := addr.String()
	t.mu.RLock()
	sid, ok := t.byAddr[key]
	t.mu.RUnlock()
	if ok {
		return sid
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if sid, ok := t.byAddr[key]; ok {
		return sid
	}
	if len(t.bySID) >= 2048 {
		removed := 0
		for k, s := range t.byAddr {
			delete(t.byAddr, k)
			delete(t.bySID, s)
			removed++
			if removed >= 256 {
				break
			}
		}
	}
	raw := uint16(t.nextID.Add(1) & 0xffff)
	if raw == 0 {
		raw = uint16(t.nextID.Add(1) & 0xffff)
	}
	sid = raw
	cp := &net.UDPAddr{IP: append(net.IP(nil), addr.IP...), Port: addr.Port, Zone: addr.Zone}
	t.byAddr[key] = sid
	t.bySID[sid] = cp
	return sid
}

func (t *byovpsBedrockTable) lookup(sid uint16) *net.UDPAddr {
	t.mu.RLock()
	addr := t.bySID[sid]
	t.mu.RUnlock()
	return addr
}

func (m *VPSBridgeManager) dialAndAuthorize(ctx context.Context, opts VPSBridgeOptions) (
	qConn *quic.Conn,
	ctrlStream *quic.Stream,
	udpConn *net.UDPConn,
	boundJava int,
	boundBedrock int,
	err error,
) {
	ctrlPort := opts.ControlPort
	if ctrlPort <= 0 {
		ctrlPort = byovpsDefaultCtrlPort
	}
	targetAddr := net.JoinHostPort(opts.VPSHost, strconv.Itoa(ctrlPort))
	remoteUDP, err := net.ResolveUDPAddr("udp", targetAddr)
	if err != nil {
		return nil, nil, nil, 0, 0, fmt.Errorf("VPS adresi cozumlenemedi: %w", err)
	}

	networkType := "udp4"
	localBind := &net.UDPAddr{IP: net.IPv4zero, Port: 0}
	if remoteUDP.IP.To4() == nil {
		networkType = "udp6"
		localBind = &net.UDPAddr{IP: net.IPv6zero, Port: 0}
	}
	udpConn, err = net.ListenUDP(networkType, localBind)
	if err != nil {
		return nil, nil, nil, 0, 0, fmt.Errorf("yerel QUIC UDP soketi acilamadi: %w", err)
	}

	tr := &quic.Transport{Conn: udpConn}
	tlsCfg := &tls.Config{
		InsecureSkipVerify: true,
		NextProtos:         []string{byovpsALPN},
	}

	dialCtx, cancelDial := context.WithTimeout(ctx, 9*time.Second)
	defer cancelDial()
	qConn, err = tr.Dial(dialCtx, remoteUDP, tlsCfg, byovpsQuicConfig())
	if err != nil {
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, fmt.Errorf("VPS sunucusuna baglanilamadi (%s): %w", targetAddr, err)
	}

	ctrlStream, err = qConn.OpenStreamSync(dialCtx)
	if err != nil {
		_ = qConn.CloseWithError(1, "open control failed")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, err
	}
	if _, err := ctrlStream.Write([]byte{0x01}); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(1, "control hello failed")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, err
	}

	var nonce [16]byte
	_ = ctrlStream.SetReadDeadline(time.Now().Add(7 * time.Second))
	if _, err := io.ReadFull(ctrlStream, nonce[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(2, "nonce read failed")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, fmt.Errorf("VPS kimlik dogrulama cevabi alinamadi: %w", err)
	}

	var flags byte
	if opts.LocalJavaPort > 0 {
		flags |= byovpsFlagWantJava
	}
	if opts.LocalBedrockPort > 0 {
		flags |= byovpsFlagWantBedrock
	}

	var reqBuf [37]byte
	copy(reqBuf[:32], computeBYOVPSHMAC(opts.Secret, "client", nonce[:]))
	binary.BigEndian.PutUint16(reqBuf[32:34], uint16(maxZeroInt(opts.RemoteJavaPort)))
	binary.BigEndian.PutUint16(reqBuf[34:36], uint16(maxZeroInt(opts.RemoteBedrockPort)))
	reqBuf[36] = flags
	if _, err := ctrlStream.Write(reqBuf[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(3, "auth write failed")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, err
	}

	var ackHeader [1]byte
	if _, err := io.ReadFull(ctrlStream, ackHeader[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(4, "auth ack read failed")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, errors.New("VPS gizli anahtari reddedildi veya baglanti koptu")
	}
	if ackHeader[0] != 0x01 {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(403, "unauthorized")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, errors.New("VPS gizli anahtari (secret) hatali")
	}

	var ackBody [36]byte
	if _, err := io.ReadFull(ctrlStream, ackBody[:]); err != nil {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(5, "auth proof read failed")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, err
	}
	_ = ctrlStream.SetReadDeadline(time.Time{})

	expectedServerMAC := computeBYOVPSHMAC(opts.Secret, "server", nonce[:])
	if !hmac.Equal(ackBody[:32], expectedServerMAC) {
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(403, "server proof mismatch")
		_ = tr.Close()
		_ = udpConn.Close()
		return nil, nil, nil, 0, 0, errors.New("VPS sunucu kimlik imzasi dogrulanamadi")
	}

	boundJava = int(binary.BigEndian.Uint16(ackBody[32:34]))
	boundBedrock = int(binary.BigEndian.Uint16(ackBody[34:36]))
	return qConn, ctrlStream, udpConn, boundJava, boundBedrock, nil
}

func maxZeroInt(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// Start connects the Minecraft host to a user-owned VPS running `sekailab-daemon --relay`.
func (m *VPSBridgeManager) Start(opts VPSBridgeOptions) (models.BYOVPSState, error) {
	_ = m.Stop()

	host := strings.TrimSpace(opts.VPSHost)
	secret := strings.TrimSpace(opts.Secret)
	ctrlPort := opts.ControlPort
	if ctrlPort <= 0 {
		ctrlPort = byovpsDefaultCtrlPort
	}
	if host == "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.failLocked(host, ctrlPort, errors.New("VPS IP veya domain adresi gerekli"))
	}
	if secret == "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.failLocked(host, ctrlPort, errors.New("VPS gizli anahtari (secret) gerekli"))
	}
	if opts.LocalJavaPort <= 0 && opts.LocalBedrockPort <= 0 {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.failLocked(host, ctrlPort, errors.New("yonlendirilecek Java veya Bedrock yerel portu bulunamadi"))
	}

	opts.VPSHost = host
	opts.Secret = secret
	opts.ControlPort = ctrlPort

	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.stopSeq++
	seq := m.stopSeq
	m.cancel = cancel
	m.opts = opts
	m.mu.Unlock()

	qConn, ctrlStream, udpConn, boundJava, boundBedrock, err := m.dialAndAuthorize(ctx, opts)
	if err != nil {
		cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.stopSeq == seq {
			m.cancel = nil
			return m.failLocked(host, ctrlPort, err)
		}
		return m.state, err
	}

	m.mu.Lock()
	if m.stopSeq != seq {
		m.mu.Unlock()
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(0, "stopped")
		_ = udpConn.Close()
		return m.Status(), errors.New("BYO VPS durduruldu")
	}
	m.applyConnectedStateLocked(host, ctrlPort, opts.LocalJavaPort, opts.LocalBedrockPort, boundJava, boundBedrock)
	st := m.state
	m.mu.Unlock()

	go m.supervisorLoop(ctx, seq, opts, qConn, ctrlStream, udpConn)
	return st, nil
}

func (m *VPSBridgeManager) applyConnectedStateLocked(
	host string,
	ctrlPort int,
	localJava int,
	localBedrock int,
	boundJava int,
	boundBedrock int,
) {
	javaAddr := ""
	if boundJava > 0 {
		javaAddr = net.JoinHostPort(host, strconv.Itoa(boundJava))
	}
	bedrockAddr := ""
	if boundBedrock > 0 {
		bedrockAddr = net.JoinHostPort(host, strconv.Itoa(boundBedrock))
	}
	m.state = models.BYOVPSState{
		Running:           true,
		VPSHost:           host,
		ControlPort:       ctrlPort,
		RemoteJavaPort:    boundJava,
		RemoteBedrockPort: boundBedrock,
		LocalJavaPort:     localJava,
		LocalBedrockPort:  localBedrock,
		JavaAddress:       javaAddr,
		BedrockAddress:    bedrockAddr,
		LatencyMs:         m.state.LatencyMs,
		LastError:         "",
	}
}

func (m *VPSBridgeManager) supervisorLoop(
	ctx context.Context,
	seq uint64,
	opts VPSBridgeOptions,
	qConn *quic.Conn,
	ctrlStream *quic.Stream,
	udpConn *net.UDPConn,
) {
	backoff := 2 * time.Second
	for {
		m.runActiveBridgeSession(ctx, seq, opts, qConn, ctrlStream, udpConn)
		_ = ctrlStream.Close()
		_ = qConn.CloseWithError(0, "reconnect")
		_ = udpConn.Close()

		if ctx.Err() != nil {
			return
		}

		for ctx.Err() == nil {
			m.mu.Lock()
			if m.stopSeq != seq {
				m.mu.Unlock()
				return
			}
			m.state.LastError = "VPS baglantisi koptu, yeniden baglaniliyor..."
			m.mu.Unlock()

			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}

			var boundJava, boundBedrock int
			var err error
			qConn, ctrlStream, udpConn, boundJava, boundBedrock, err = m.dialAndAuthorize(ctx, opts)
			if err == nil {
				m.mu.Lock()
				if m.stopSeq == seq {
					m.applyConnectedStateLocked(opts.VPSHost, opts.ControlPort, opts.LocalJavaPort, opts.LocalBedrockPort, boundJava, boundBedrock)
				}
				m.mu.Unlock()
				backoff = 2 * time.Second
				break
			}
			m.mu.Lock()
			if m.stopSeq == seq {
				m.state.LastError = err.Error()
			}
			m.mu.Unlock()
			if backoff < 15*time.Second {
				backoff *= 2
				if backoff > 15*time.Second {
					backoff = 15 * time.Second
				}
			}
		}
	}
}

func (m *VPSBridgeManager) runActiveBridgeSession(
	rootCtx context.Context,
	seq uint64,
	opts VPSBridgeOptions,
	qConn *quic.Conn,
	ctrlStream *quic.Stream,
	_ *net.UDPConn,
) {
	sessCtx, cancel := context.WithCancel(rootCtx)
	defer cancel()

	var bedrockMu sync.Mutex
	bedrockConns := make(map[uint16]*net.UDPConn)
	defer func() {
		bedrockMu.Lock()
		for _, uc := range bedrockConns {
			_ = uc.Close()
		}
		bedrockMu.Unlock()
	}()

	getLocalBedrockConn := func(sid uint16) *net.UDPConn {
		if opts.LocalBedrockPort <= 0 {
			return nil
		}
		bedrockMu.Lock()
		uc := bedrockConns[sid]
		if uc != nil {
			bedrockMu.Unlock()
			return uc
		}
		target, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("127.0.0.1:%d", opts.LocalBedrockPort))
		if err != nil {
			bedrockMu.Unlock()
			return nil
		}
		uc, err = net.DialUDP("udp4", nil, target)
		if err != nil {
			bedrockMu.Unlock()
			return nil
		}
		bedrockConns[sid] = uc
		bedrockMu.Unlock()

		go func(id uint16, c *net.UDPConn) {
			buf := make([]byte, 4096)
			for {
				_ = c.SetReadDeadline(time.Now().Add(90 * time.Second))
				n, rErr := c.Read(buf)
				if rErr != nil {
					bedrockMu.Lock()
					if bedrockConns[id] == c {
						delete(bedrockConns, id)
					}
					bedrockMu.Unlock()
					_ = c.Close()
					return
				}
				if n <= 0 {
					continue
				}
				pkt := make([]byte, 3+n)
				pkt[0] = byovpsStreamBedrock
				binary.BigEndian.PutUint16(pkt[1:3], id)
				copy(pkt[3:], buf[:n])
				if sErr := qConn.SendDatagram(pkt); sErr != nil {
					var tooLarge *quic.DatagramTooLargeError
					if errors.As(sErr, &tooLarge) {
						if fb, fErr := qConn.OpenStreamSync(sessCtx); fErr == nil {
							_, _ = fb.Write([]byte{byovpsStreamBedrock})
							_ = writeBedrockFallbackFrame(fb, id, buf[:n])
							_ = fb.Close()
						}
					}
				}
			}
		}(sid, uc)

		return uc
	}

	// Accept reverse-opened streams from the VPS for Java TCP & fallback Bedrock UDP.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			qs, err := qConn.AcceptStream(sessCtx)
			if err != nil {
				cancel()
				return
			}
			go func(stream *quic.Stream) {
				var hdr [1]byte
				if _, err := io.ReadFull(stream, hdr[:]); err != nil {
					_ = stream.Close()
					return
				}
				switch hdr[0] {
				case byovpsStreamJavaTCP:
					if opts.LocalJavaPort <= 0 {
						_ = stream.Close()
						return
					}
					localConn, dErr := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", opts.LocalJavaPort), 4*time.Second)
					if dErr != nil {
						_ = stream.Close()
						return
					}
					pipeBYOVPSStream(stream, localConn)
				case byovpsStreamBedrock:
					defer stream.Close()
					for {
						sid, payload, rErr := readBedrockFallbackFrame(stream)
						if rErr != nil {
							return
						}
						if uc := getLocalBedrockConn(sid); uc != nil {
							_, _ = uc.Write(payload)
						}
					}
				default:
					_ = stream.Close()
				}
			}(qs)
		}
	}()

	// Receive Bedrock UDP datagrams from the VPS.
	if opts.LocalBedrockPort > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				pkt, err := qConn.ReceiveDatagram(sessCtx)
				if err != nil {
					return
				}
				if len(pkt) < 4 || pkt[0] != byovpsStreamBedrock {
					continue
				}
				sid := binary.BigEndian.Uint16(pkt[1:3])
				if uc := getLocalBedrockConn(sid); uc != nil {
					_, _ = uc.Write(pkt[3:])
				}
			}
		}()
	}

	// Ping/pong keepalive & RTT measurement on control stream.
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()

		sendPing := func() error {
			var pkt [9]byte
			pkt[0] = byovpsCtrlPing
			binary.BigEndian.PutUint64(pkt[1:9], uint64(time.Now().UnixNano()))
			if _, err := ctrlStream.Write(pkt[:]); err != nil {
				return err
			}
			_ = ctrlStream.SetReadDeadline(time.Now().Add(8 * time.Second))
			var pong [9]byte
			if _, err := io.ReadFull(ctrlStream, pong[:]); err != nil {
				return err
			}
			_ = ctrlStream.SetReadDeadline(time.Time{})
			if pong[0] == byovpsCtrlPong {
				sentAt := int64(binary.BigEndian.Uint64(pong[1:9]))
				rtt := time.Since(time.Unix(0, sentAt)).Milliseconds()
				if rtt < 1 {
					rtt = 1
				}
				m.mu.Lock()
				if m.stopSeq == seq {
					m.state.LatencyMs = rtt
				}
				m.mu.Unlock()
			}
			return nil
		}

		if err := sendPing(); err != nil {
			cancel()
			return
		}
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-ticker.C:
				if err := sendPing(); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	<-sessCtx.Done()
	wg.Wait()
}

// Stop tears down the BYO VPS bridge connection and resets state.
func (m *VPSBridgeManager) Stop() error {
	m.mu.Lock()
	m.stopSeq++
	cancel := m.cancel
	m.cancel = nil
	host := m.state.VPSHost
	ctrlPort := m.state.ControlPort
	m.state = models.BYOVPSState{
		Running:     false,
		VPSHost:     host,
		ControlPort: ctrlPort,
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return nil
}
