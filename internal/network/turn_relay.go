package network

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

const (
	turnMagicCookie          = uint32(0x2112A442)
	turnMsgAllocateReq       = uint16(0x0003)
	turnMsgAllocateResp      = uint16(0x0103)
	turnMsgAllocateErr       = uint16(0x0113)
	turnMsgRefreshReq        = uint16(0x0004)
	turnMsgRefreshResp       = uint16(0x0104)
	turnMsgRefreshErr        = uint16(0x0114)
	turnMsgCreatePermReq     = uint16(0x0008)
	turnMsgCreatePermResp    = uint16(0x0108)
	turnMsgCreatePermErr     = uint16(0x0118)
	turnMsgSendIndication    = uint16(0x0016)
	turnMsgDataIndication    = uint16(0x0017)
	turnAttrUsername         = uint16(0x0006)
	turnAttrMessageIntegrity = uint16(0x0008)
	turnAttrErrorCode        = uint16(0x0009)
	turnAttrLifetime         = uint16(0x000D)
	turnAttrXorPeerAddr      = uint16(0x0012)
	turnAttrData             = uint16(0x0013)
	turnAttrRealm            = uint16(0x0014)
	turnAttrNonce            = uint16(0x0015)
	turnAttrXorRelayedAddr   = uint16(0x0016)
	turnAttrReqTransport     = uint16(0x0019)
	turnAttrFingerprint      = uint16(0x8028)
)

var (
	cloudflareTURNAPIBase = "https://rtc.live.cloudflare.com"
	defaultFreeTURNList   = []TURNServerConfig{
		{Addr: "openrelay.metered.ca:80", Username: "openrelayproject", Credential: "openrelayproject", Label: "OpenRelay:80"},
		{Addr: "openrelay.metered.ca:443", Username: "openrelayproject", Credential: "openrelayproject", Label: "OpenRelay:443"},
	}
)

// TURNServerConfig defines a UDP RFC 5766 TURN server entry.
type TURNServerConfig struct {
	Addr       string
	Username   string
	Credential string
	Label      string
}

func parseTURNAddress(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "stun:") || strings.HasPrefix(lower, "stuns:") {
		return ""
	}
	isSecure := strings.HasPrefix(lower, "turns:")
	if strings.HasPrefix(lower, "turn:") {
		s = s[len("turn:"):]
	} else if isSecure {
		s = s[len("turns:"):]
	}
	if qIdx := strings.IndexAny(s, "?#"); qIdx >= 0 {
		query := strings.ToLower(s[qIdx:])
		if strings.Contains(query, "transport=tcp") {
			return ""
		}
		s = s[:qIdx]
	}
	if isSecure {
		// Standard UDP PacketConn allocation uses plain UDP TURN (turn:), not TLS/TCP.
		return ""
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	return net.JoinHostPort(strings.Trim(s, "[]"), "3478")
}

// FetchCloudflareTURNServers requests short-lived TURN credentials from Cloudflare Calls/Realtime API.
func FetchCloudflareTURNServers(ctx context.Context, tokenID, apiToken string) ([]TURNServerConfig, error) {
	tokenID = strings.TrimSpace(tokenID)
	apiToken = strings.TrimSpace(apiToken)
	if tokenID == "" || apiToken == "" {
		return nil, fmt.Errorf("Cloudflare TURN Token ID ve API Token gerekli")
	}

	endpoint := fmt.Sprintf("%s/v1/turn/keys/%s/credentials/generate-ice-servers", strings.TrimRight(cloudflareTURNAPIBase, "/"), tokenID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(`{"ttl":86400}`))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("Cloudflare TURN HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		IceServers []struct {
			URLs       []string `json:"urls"`
			Username   string   `json:"username"`
			Credential string   `json:"credential"`
		} `json:"iceServers"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&parsed); err != nil {
		return nil, err
	}

	var out []TURNServerConfig
	seen := make(map[string]bool)
	for _, entry := range parsed.IceServers {
		if entry.Username == "" || entry.Credential == "" {
			continue
		}
		for _, u := range entry.URLs {
			addr := parseTURNAddress(u)
			if addr == "" || seen[addr] {
				continue
			}
			seen[addr] = true
			out = append(out, TURNServerConfig{
				Addr:       addr,
				Username:   entry.Username,
				Credential: entry.Credential,
				Label:      "Cloudflare (" + addr + ")",
			})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Cloudflare yanitinda UDP TURN adresi bulunamadi")
	}
	return out, nil
}

// ResolveTURNConfigs resolves prioritized TURN relay servers from AppConfig, falling back to free public OpenRelay nodes.
func ResolveTURNConfigs(ctx context.Context, cfg models.AppConfig) []TURNServerConfig {
	var out []TURNServerConfig
	seen := make(map[string]bool)
	add := func(item TURNServerConfig) {
		addr := parseTURNAddress(item.Addr)
		if addr == "" || seen[addr] {
			return
		}
		seen[addr] = true
		item.Addr = addr
		if item.Label == "" {
			item.Label = addr
		}
		out = append(out, item)
	}

	if cfg.CloudflareTurnTokenID != "" && cfg.CloudflareTurnAPIToken != "" {
		cfCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cfList, err := FetchCloudflareTURNServers(cfCtx, cfg.CloudflareTurnTokenID, cfg.CloudflareTurnAPIToken)
		cancel()
		if err == nil {
			for _, item := range cfList {
				add(item)
			}
		}
	}

	if custom := strings.TrimSpace(cfg.P2PTurnURL); custom != "" {
		add(TURNServerConfig{
			Addr:       custom,
			Username:   strings.TrimSpace(cfg.P2PTurnUser),
			Credential: cfg.P2PTurnPass,
			Label:      "Custom TURN (" + parseTURNAddress(custom) + ")",
		})
	}

	for _, def := range defaultFreeTURNList {
		add(def)
	}
	return out
}

type turnRecvPacket struct {
	from *net.UDPAddr
	data []byte
}

type turnTransactionResp struct {
	msgType uint16
	attrs   map[uint16][]byte
	txID    [12]byte
}

// TURNRelayConn implements net.PacketConn multiplexed over a single RFC 5766 UDP TURN allocation.
type TURNRelayConn struct {
	udpConn    *net.UDPConn
	serverAddr *net.UDPAddr
	relayAddr  *net.UDPAddr
	label      string

	username   string
	credential string
	realm      string
	nonce      string

	recvCh chan turnRecvPacket

	mu           sync.Mutex
	closed       bool
	waiters      map[[12]byte]chan turnTransactionResp
	readDeadline time.Time
	deadlineWake chan struct{}
	wakeMu       sync.Mutex
	permMu       sync.Mutex
	permitted    map[string]time.Time

	cancel context.CancelFunc
	closedFlag atomic.Bool
}

// AllocateTURNWithFallback attempts UDP TURN allocation across candidate servers until one succeeds.
func AllocateTURNWithFallback(ctx context.Context, servers []TURNServerConfig) (*TURNRelayConn, string, error) {
	if len(servers) == 0 {
		servers = defaultFreeTURNList
	}
	var lastErr error
	for _, srv := range servers {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		dialCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
		conn, err := DialTURNRelay(dialCtx, srv)
		cancel()
		if err == nil {
			label := srv.Label
			if label == "" {
				label = srv.Addr
			}
			return conn, label, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("kullanilabilir TURN sunucusu bulunamadi")
	}
	return nil, "", lastErr
}

// DialTURNRelay opens a UDP socket to cfg.Addr, performs RFC 5766 Allocate with long-term auth, and returns a PacketConn.
func DialTURNRelay(ctx context.Context, cfg TURNServerConfig) (*TURNRelayConn, error) {
	targetAddr := parseTURNAddress(cfg.Addr)
	if targetAddr == "" {
		return nil, fmt.Errorf("gecersiz TURN sunucu adresi: %q", cfg.Addr)
	}
	rAddr, err := net.ResolveUDPAddr("udp", targetAddr)
	if err != nil {
		return nil, fmt.Errorf("TURN DNS cozulemedi (%s): %w", targetAddr, err)
	}

	network := "udp4"
	if rAddr.IP.To4() == nil {
		network = "udp6"
	}
	udpConn, err := net.ListenUDP(network, nil)
	if err != nil {
		return nil, err
	}
	_ = udpConn.SetReadBuffer(1024 * 1024)
	_ = udpConn.SetWriteBuffer(1024 * 1024)

	runCtx, cancel := context.WithCancel(context.Background())
	tc := &TURNRelayConn{
		udpConn:      udpConn,
		serverAddr:   rAddr,
		label:        cfg.Label,
		username:     cfg.Username,
		credential:   cfg.Credential,
		recvCh:       make(chan turnRecvPacket, 256),
		waiters:      make(map[[12]byte]chan turnTransactionResp),
		deadlineWake: make(chan struct{}),
		permitted:    make(map[string]time.Time),
		cancel:       cancel,
	}
	go tc.readLoop(runCtx)

	if err := tc.allocate(ctx); err != nil {
		_ = tc.Close()
		return nil, err
	}
	go tc.keepAliveLoop(runCtx)
	return tc, nil
}

func (tc *TURNRelayConn) RelayAddr() *net.UDPAddr {
	return tc.relayAddr
}

func (tc *TURNRelayConn) LocalAddr() net.Addr {
	if tc.relayAddr != nil {
		return tc.relayAddr
	}
	return tc.udpConn.LocalAddr()
}

func (tc *TURNRelayConn) SetDeadline(t time.Time) error {
	return tc.SetReadDeadline(t)
}

func (tc *TURNRelayConn) SetReadDeadline(t time.Time) error {
	tc.wakeMu.Lock()
	tc.readDeadline = t
	close(tc.deadlineWake)
	tc.deadlineWake = make(chan struct{})
	tc.wakeMu.Unlock()
	return nil
}

func (tc *TURNRelayConn) SetWriteDeadline(_ time.Time) error {
	return nil
}

func (tc *TURNRelayConn) Close() error {
	if !tc.closedFlag.CompareAndSwap(false, true) {
		return nil
	}
	tc.mu.Lock()
	tc.closed = true
	for id, ch := range tc.waiters {
		close(ch)
		delete(tc.waiters, id)
	}
	tc.mu.Unlock()

	// Best-effort zero-lifetime Refresh to release allocation immediately on server.
	if tc.realm != "" && tc.nonce != "" {
		pkt := tc.buildSignedRequest(turnMsgRefreshReq, []turnRawAttr{
			{typ: turnAttrLifetime, val: []byte{0, 0, 0, 0}},
		})
		_, _ = tc.udpConn.WriteToUDP(pkt, tc.serverAddr)
	}

	if tc.cancel != nil {
		tc.cancel()
	}
	tc.wakeMu.Lock()
	close(tc.deadlineWake)
	tc.deadlineWake = make(chan struct{})
	tc.wakeMu.Unlock()
	return tc.udpConn.Close()
}

func (tc *TURNRelayConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		if tc.closedFlag.Load() {
			return 0, nil, net.ErrClosed
		}

		tc.wakeMu.Lock()
		dl := tc.readDeadline
		wake := tc.deadlineWake
		tc.wakeMu.Unlock()

		var timer *time.Timer
		var timerCh <-chan time.Time
		if !dl.IsZero() {
			rem := time.Until(dl)
			if rem <= 0 {
				return 0, nil, turnTimeoutError{}
			}
			timer = time.NewTimer(rem)
			timerCh = timer.C
		}

		select {
		case pkt, ok := <-tc.recvCh:
			if timer != nil {
				timer.Stop()
			}
			if !ok {
				return 0, nil, net.ErrClosed
			}
			n := copy(p, pkt.data)
			if n < len(pkt.data) {
				return n, pkt.from, io.ErrShortBuffer
			}
			return n, pkt.from, nil
		case <-timerCh:
			return 0, nil, turnTimeoutError{}
		case <-wake:
			if timer != nil {
				timer.Stop()
			}
			if tc.closedFlag.Load() {
				return 0, nil, net.ErrClosed
			}
		}
	}
}

func (tc *TURNRelayConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if tc.closedFlag.Load() {
		return 0, net.ErrClosed
	}
	ua, ok := addr.(*net.UDPAddr)
	if !ok {
		resolved, err := net.ResolveUDPAddr("udp", addr.String())
		if err != nil {
			return 0, err
		}
		ua = resolved
	}

	// Ensure CreatePermission has been installed for this peer IP before sending indications.
	tc.ensurePermissionAsync(ua)

	var txID [12]byte
	_, _ = rand.Read(txID[:])
	attrs := []turnRawAttr{
		{typ: turnAttrXorPeerAddr, val: encodeXorAddrAttr(ua, txID)},
		{typ: turnAttrData, val: p},
	}
	pkt := encodeSTUNMessage(turnMsgSendIndication, txID, attrs)
	if _, err := tc.udpConn.WriteToUDP(pkt, tc.serverAddr); err != nil {
		return 0, err
	}
	return len(p), nil
}

// CreatePermission installs or refreshes a TURN permission for the given peer host:port or IP.
func (tc *TURNRelayConn) CreatePermission(ctx context.Context, target string) error {
	ua, err := net.ResolveUDPAddr("udp", strings.TrimSpace(target))
	if err != nil {
		return err
	}
	return tc.createPermissionAddr(ctx, ua)
}

func (tc *TURNRelayConn) ensurePermissionAsync(ua *net.UDPAddr) {
	key := ua.IP.String()
	tc.permMu.Lock()
	ts, ok := tc.permitted[key]
	if ok && time.Since(ts) < 220*time.Second {
		tc.permMu.Unlock()
		return
	}
	tc.permitted[key] = time.Now()
	tc.permMu.Unlock()

	// Synchronous best-effort quick permission request so immediate packets succeed.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := tc.createPermissionAddr(ctx, ua); err != nil {
		tc.permMu.Lock()
		delete(tc.permitted, key)
		tc.permMu.Unlock()
	}
}

func (tc *TURNRelayConn) createPermissionAddr(ctx context.Context, ua *net.UDPAddr) error {
	if ua == nil || ua.IP == nil {
		return fmt.Errorf("gecersiz TURN peer adresi")
	}
	for attempt := 0; attempt < 2; attempt++ {
		var txID [12]byte
		_, _ = rand.Read(txID[:])
		attrs := []turnRawAttr{
			{typ: turnAttrXorPeerAddr, val: encodeXorAddrAttr(ua, txID)},
		}
		req := tc.buildSignedRequestWithTx(turnMsgCreatePermReq, txID, attrs)
		resp, err := tc.doTransaction(ctx, txID, req)
		if err != nil {
			return err
		}
		if resp.msgType == turnMsgCreatePermResp {
			tc.permMu.Lock()
			tc.permitted[ua.IP.String()] = time.Now()
			tc.permMu.Unlock()
			return nil
		}
		if errCode := parseSTUNErrorCode(resp.attrs[turnAttrErrorCode]); (errCode == 401 || errCode == 438) && attempt == 0 {
			tc.updateChallengeAttrs(resp.attrs)
			continue
		}
		return fmt.Errorf("TURN CreatePermission hatasi (kod %d)", parseSTUNErrorCode(resp.attrs[turnAttrErrorCode]))
	}
	return fmt.Errorf("TURN CreatePermission basarisiz")
}

func (tc *TURNRelayConn) allocate(ctx context.Context) error {
	// Step 1: initial unauthenticated Allocate (RFC 5766 expects 401 with realm + nonce).
	var txID1 [12]byte
	_, _ = rand.Read(txID1[:])
	req1 := encodeSTUNMessage(turnMsgAllocateReq, txID1, []turnRawAttr{
		{typ: turnAttrReqTransport, val: []byte{17, 0, 0, 0}}, // UDP
		{typ: turnAttrLifetime, val: uint32Bytes(600)},
	})
	resp1, err := tc.doTransaction(ctx, txID1, req1)
	if err != nil {
		return err
	}
	if resp1.msgType == turnMsgAllocateResp {
		relayed, pErr := parseXorAddrAttr(resp1.attrs[turnAttrXorRelayedAddr], resp1.txID)
		if pErr != nil {
			return pErr
		}
		tc.relayAddr = relayed
		return nil
	}

	errCode := parseSTUNErrorCode(resp1.attrs[turnAttrErrorCode])
	if errCode != 401 && errCode != 438 {
		return fmt.Errorf("TURN Allocate reddedildi (kod %d)", errCode)
	}
	tc.updateChallengeAttrs(resp1.attrs)

	// Step 2: authenticated Allocate with USERNAME, REALM, NONCE, MESSAGE-INTEGRITY, FINGERPRINT.
	for attempt := 0; attempt < 2; attempt++ {
		var txID2 [12]byte
		_, _ = rand.Read(txID2[:])
		req2 := tc.buildSignedRequestWithTx(turnMsgAllocateReq, txID2, []turnRawAttr{
			{typ: turnAttrReqTransport, val: []byte{17, 0, 0, 0}},
			{typ: turnAttrLifetime, val: uint32Bytes(600)},
		})
		resp2, err := tc.doTransaction(ctx, txID2, req2)
		if err != nil {
			return err
		}
		if resp2.msgType == turnMsgAllocateResp {
			relayed, pErr := parseXorAddrAttr(resp2.attrs[turnAttrXorRelayedAddr], resp2.txID)
			if pErr != nil {
				return pErr
			}
			tc.relayAddr = relayed
			return nil
		}
		code2 := parseSTUNErrorCode(resp2.attrs[turnAttrErrorCode])
		if code2 == 438 && attempt == 0 {
			tc.updateChallengeAttrs(resp2.attrs)
			continue
		}
		return fmt.Errorf("TURN Allocate kimlik dogrulama hatasi (kod %d)", code2)
	}
	return fmt.Errorf("TURN Allocate basarisiz")
}

func (tc *TURNRelayConn) updateChallengeAttrs(attrs map[uint16][]byte) {
	if r, ok := attrs[turnAttrRealm]; ok {
		tc.realm = string(r)
	}
	if n, ok := attrs[turnAttrNonce]; ok {
		tc.nonce = string(n)
	}
}

func (tc *TURNRelayConn) keepAliveLoop(ctx context.Context) {
	ticker := time.NewTicker(210 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			var txID [12]byte
			_, _ = rand.Read(txID[:])
			pkt := tc.buildSignedRequestWithTx(turnMsgRefreshReq, txID, []turnRawAttr{
				{typ: turnAttrLifetime, val: uint32Bytes(600)},
			})
			resp, err := tc.doTransaction(rCtx, txID, pkt)
			if err == nil && resp.msgType == turnMsgRefreshErr {
				code := parseSTUNErrorCode(resp.attrs[turnAttrErrorCode])
				if code == 438 || code == 401 {
					tc.updateChallengeAttrs(resp.attrs)
					_, _ = rand.Read(txID[:])
					pkt2 := tc.buildSignedRequestWithTx(turnMsgRefreshReq, txID, []turnRawAttr{
						{typ: turnAttrLifetime, val: uint32Bytes(600)},
					})
					_, _ = tc.doTransaction(rCtx, txID, pkt2)
				}
			}
			cancel()

			tc.permMu.Lock()
			var ips []string
			for ip := range tc.permitted {
				ips = append(ips, ip)
			}
			tc.permMu.Unlock()
			for _, ipStr := range ips {
				if ip := net.ParseIP(ipStr); ip != nil {
					pCtx, pCancel := context.WithTimeout(ctx, 2*time.Second)
					_ = tc.createPermissionAddr(pCtx, &net.UDPAddr{IP: ip, Port: 0})
					pCancel()
				}
			}
		}
	}
}

func (tc *TURNRelayConn) doTransaction(ctx context.Context, txID [12]byte, pkt []byte) (turnTransactionResp, error) {
	ch := make(chan turnTransactionResp, 2)
	tc.mu.Lock()
	if tc.closed {
		tc.mu.Unlock()
		return turnTransactionResp{}, net.ErrClosed
	}
	tc.waiters[txID] = ch
	tc.mu.Unlock()
	defer func() {
		tc.mu.Lock()
		delete(tc.waiters, txID)
		tc.mu.Unlock()
	}()

	if _, err := tc.udpConn.WriteToUDP(pkt, tc.serverAddr); err != nil {
		return turnTransactionResp{}, err
	}

	retry := time.NewTicker(550 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case resp, ok := <-ch:
			if !ok {
				return turnTransactionResp{}, net.ErrClosed
			}
			return resp, nil
		case <-retry.C:
			_, _ = tc.udpConn.WriteToUDP(pkt, tc.serverAddr)
		case <-ctx.Done():
			return turnTransactionResp{}, ctx.Err()
		}
	}
}

func (tc *TURNRelayConn) readLoop(ctx context.Context) {
	buf := make([]byte, 8192)
	for {
		if ctx.Err() != nil {
			return
		}
		n, _, err := tc.udpConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < 20 {
			continue
		}
		pkt := buf[:n]
		if binary.BigEndian.Uint32(pkt[4:8]) != turnMagicCookie {
			continue
		}
		msgType := binary.BigEndian.Uint16(pkt[0:2])
		var txID [12]byte
		copy(txID[:], pkt[8:20])
		attrs := parseSTUNAttrs(pkt)

		if msgType == turnMsgDataIndication {
			peerAddr, pErr := parseXorAddrAttr(attrs[turnAttrXorPeerAddr], txID)
			payload := attrs[turnAttrData]
			if pErr == nil && len(payload) > 0 {
				cp := make([]byte, len(payload))
				copy(cp, payload)
				select {
				case tc.recvCh <- turnRecvPacket{from: peerAddr, data: cp}:
				default:
				}
			}
			continue
		}

		tc.mu.Lock()
		ch := tc.waiters[txID]
		tc.mu.Unlock()
		if ch != nil {
			select {
			case ch <- turnTransactionResp{msgType: msgType, attrs: attrs, txID: txID}:
			default:
			}
		}
	}
}

func (tc *TURNRelayConn) buildSignedRequest(msgType uint16, extra []turnRawAttr) []byte {
	var txID [12]byte
	_, _ = rand.Read(txID[:])
	return tc.buildSignedRequestWithTx(msgType, txID, extra)
}

func (tc *TURNRelayConn) buildSignedRequestWithTx(msgType uint16, txID [12]byte, extra []turnRawAttr) []byte {
	attrs := append([]turnRawAttr{}, extra...)
	if tc.username != "" {
		attrs = append(attrs, turnRawAttr{typ: turnAttrUsername, val: []byte(tc.username)})
	}
	if tc.realm != "" {
		attrs = append(attrs, turnRawAttr{typ: turnAttrRealm, val: []byte(tc.realm)})
	}
	if tc.nonce != "" {
		attrs = append(attrs, turnRawAttr{typ: turnAttrNonce, val: []byte(tc.nonce)})
	}

	raw := encodeSTUNMessage(msgType, txID, attrs)
	if tc.username == "" || tc.realm == "" {
		return raw
	}

	// RFC 5389 MESSAGE-INTEGRITY over message with length adjusted to include integrity attr (+24 bytes).
	keySum := md5.Sum([]byte(tc.username + ":" + tc.realm + ":" + tc.credential))
	msgLenWithIntegrity := uint16(len(raw) - 20 + 24)
	binary.BigEndian.PutUint16(raw[2:4], msgLenWithIntegrity)
	mac := hmac.New(sha1.New, keySum[:])
	mac.Write(raw)
	integrity := mac.Sum(nil) // 20 bytes

	var full bytes.Buffer
	full.Grow(len(raw) + 24 + 8)
	full.Write(raw)
	_ = binary.Write(&full, binary.BigEndian, turnAttrMessageIntegrity)
	_ = binary.Write(&full, binary.BigEndian, uint16(20))
	full.Write(integrity)

	// Append FINGERPRINT (+8 bytes) with length adjusted to final length.
	out := full.Bytes()
	msgLenWithFP := uint16(len(out) - 20 + 8)
	binary.BigEndian.PutUint16(out[2:4], msgLenWithFP)
	fp := crc32.ChecksumIEEE(out) ^ 0x5354554E
	out = append(out, byte(turnAttrFingerprint>>8), byte(turnAttrFingerprint&0xff), 0x00, 0x04)
	var fpBuf [4]byte
	binary.BigEndian.PutUint32(fpBuf[:], fp)
	out = append(out, fpBuf[:]...)
	return out
}

type turnRawAttr struct {
	typ uint16
	val []byte
}

func encodeSTUNMessage(msgType uint16, txID [12]byte, attrs []turnRawAttr) []byte {
	var body bytes.Buffer
	for _, a := range attrs {
		_ = binary.Write(&body, binary.BigEndian, a.typ)
		_ = binary.Write(&body, binary.BigEndian, uint16(len(a.val)))
		body.Write(a.val)
		if pad := (4 - (len(a.val) % 4)) % 4; pad > 0 {
			body.Write(make([]byte, pad))
		}
	}
	pkt := make([]byte, 20+body.Len())
	binary.BigEndian.PutUint16(pkt[0:2], msgType)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(body.Len()))
	binary.BigEndian.PutUint32(pkt[4:8], turnMagicCookie)
	copy(pkt[8:20], txID[:])
	copy(pkt[20:], body.Bytes())
	return pkt
}

func parseSTUNAttrs(pkt []byte) map[uint16][]byte {
	out := make(map[uint16][]byte)
	if len(pkt) < 20 {
		return out
	}
	msgLen := int(binary.BigEndian.Uint16(pkt[2:4]))
	end := 20 + msgLen
	if end > len(pkt) {
		end = len(pkt)
	}
	off := 20
	for off+4 <= end {
		typ := binary.BigEndian.Uint16(pkt[off : off+2])
		aLen := int(binary.BigEndian.Uint16(pkt[off+2 : off+4]))
		vStart := off + 4
		vEnd := vStart + aLen
		if vEnd > end {
			break
		}
		cp := make([]byte, aLen)
		copy(cp, pkt[vStart:vEnd])
		out[typ] = cp
		pad := (4 - (aLen % 4)) % 4
		off = vEnd + pad
	}
	return out
}

func parseSTUNErrorCode(raw []byte) int {
	if len(raw) < 4 {
		return 0
	}
	class := int(raw[2] & 0x07)
	num := int(raw[3])
	return class*100 + num
}

func encodeXorAddrAttr(ua *net.UDPAddr, txID [12]byte) []byte {
	port := uint16(ua.Port) ^ uint16(turnMagicCookie>>16)
	if ip4 := ua.IP.To4(); ip4 != nil {
		out := make([]byte, 8)
		out[1] = 0x01
		binary.BigEndian.PutUint16(out[2:4], port)
		out[4] = ip4[0] ^ 0x21
		out[5] = ip4[1] ^ 0x12
		out[6] = ip4[2] ^ 0xA4
		out[7] = ip4[3] ^ 0x42
		return out
	}
	ip16 := ua.IP.To16()
	if ip16 == nil {
		ip16 = net.IPv6zero
	}
	mask := make([]byte, 16)
	binary.BigEndian.PutUint32(mask[0:4], turnMagicCookie)
	copy(mask[4:16], txID[:])
	out := make([]byte, 20)
	out[1] = 0x02
	binary.BigEndian.PutUint16(out[2:4], port)
	for i := 0; i < 16; i++ {
		out[4+i] = ip16[i] ^ mask[i]
	}
	return out
}

func parseXorAddrAttr(val []byte, txID [12]byte) (*net.UDPAddr, error) {
	if len(val) < 8 {
		return nil, errors.New("short XOR-ADDR attribute")
	}
	xPort := binary.BigEndian.Uint16(val[2:4]) ^ uint16(turnMagicCookie>>16)
	switch val[1] {
	case 0x01:
		ip := net.IPv4(val[4]^0x21, val[5]^0x12, val[6]^0xA4, val[7]^0x42)
		return &net.UDPAddr{IP: ip, Port: int(xPort)}, nil
	case 0x02:
		if len(val) < 20 {
			return nil, errors.New("short IPv6 XOR-ADDR attribute")
		}
		mask := make([]byte, 16)
		binary.BigEndian.PutUint32(mask[0:4], turnMagicCookie)
		copy(mask[4:16], txID[:])
		ip := make(net.IP, 16)
		for i := 0; i < 16; i++ {
			ip[i] = val[4+i] ^ mask[i]
		}
		return &net.UDPAddr{IP: ip, Port: int(xPort)}, nil
	default:
		return nil, fmt.Errorf("unsupported address family: 0x%02x", val[1])
	}
}

func uint32Bytes(v uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return b[:]
}

type turnTimeoutError struct{}

func (turnTimeoutError) Error() string   { return "i/o timeout" }
func (turnTimeoutError) Timeout() bool   { return true }
func (turnTimeoutError) Temporary() bool { return true }
