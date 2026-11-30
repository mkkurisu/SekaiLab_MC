package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	defaultSleepMOTD       = "§b[Uyku Modu] §fKatilinca otomatik uyanir — SekaiLab MC"
	defaultSleepDisconnect = "§aSunucu uyandiriliyor! §7(10-20 saniye icinde tekrar baglanin — SekaiLab MC)"
	sleepProxyMaxPacketLen = 65536
)

var raknetOfflineMagic = []byte{
	0x00, 0xff, 0xff, 0x00,
	0xfe, 0xfe, 0xfe, 0xfe,
	0xfd, 0xfd, 0xfd, 0xfd,
	0x12, 0x34, 0x56, 0x78,
}

// SleepProxyConfig configures idle status-answering & wake-on-join listeners for a sleeping server.
type SleepProxyConfig struct {
	BindAddr    string
	JavaPort    int
	BedrockPort int
	MaxPlayers  int
	SleepMOTD   string
	ServerName  string
	OnWake      func()
}

// SleepProxy binds lightweight Java TCP and/or Bedrock UDP listeners that reply to server list pings
// without starting Minecraft, and wake the real server when a player attempts to join.
type SleepProxy struct {
	cfg SleepProxyConfig

	mu       sync.Mutex
	closed   bool
	tcpLn    net.Listener
	udpConn  *net.UDPConn
	wakeOnce sync.Once
	wg       sync.WaitGroup
}

// StartSleepProxy starts a SleepProxy on the configured Java/Bedrock ports.
func StartSleepProxy(cfg SleepProxyConfig) (*SleepProxy, error) {
	if cfg.MaxPlayers <= 0 {
		cfg.MaxPlayers = 20
	}
	if strings.TrimSpace(cfg.SleepMOTD) == "" {
		cfg.SleepMOTD = defaultSleepMOTD
	}
	if strings.TrimSpace(cfg.ServerName) == "" {
		cfg.ServerName = "SekaiLab MC"
	}

	sp := &SleepProxy{cfg: cfg}
	bindHost := strings.TrimSpace(cfg.BindAddr)
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}

	if cfg.JavaPort > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", bindHost, cfg.JavaPort))
		if err != nil {
			return nil, fmt.Errorf("sleep java proxy bind failed (port %d): %w", cfg.JavaPort, err)
		}
		sp.tcpLn = ln
	}

	if cfg.BedrockPort > 0 {
		bindIP := net.ParseIP(bindHost)
		if bindIP == nil {
			bindIP = net.IPv4zero
		}
		addr := &net.UDPAddr{IP: bindIP, Port: cfg.BedrockPort}
		udpConn, err := net.ListenUDP("udp4", addr)
		if err != nil {
			if sp.tcpLn != nil {
				_ = sp.tcpLn.Close()
			}
			return nil, fmt.Errorf("sleep bedrock proxy bind failed (port %d): %w", cfg.BedrockPort, err)
		}
		sp.udpConn = udpConn
	}

	if sp.tcpLn != nil {
		sp.wg.Add(1)
		go sp.serveJava()
	}
	if sp.udpConn != nil {
		sp.wg.Add(1)
		go sp.serveBedrock()
	}
	return sp, nil
}

func (sp *SleepProxy) closeListeners() {
	sp.mu.Lock()
	if sp.closed {
		sp.mu.Unlock()
		return
	}
	sp.closed = true
	tcpLn := sp.tcpLn
	udpConn := sp.udpConn
	sp.mu.Unlock()

	if tcpLn != nil {
		_ = tcpLn.Close()
	}
	if udpConn != nil {
		_ = udpConn.Close()
	}
}

// Close closes the proxy listeners synchronously and waits for serve loops to exit.
func (sp *SleepProxy) Close() {
	sp.closeListeners()
	sp.wg.Wait()
}

// JavaAddr returns the bound Java TCP listener address if active.
func (sp *SleepProxy) JavaAddr() string {
	if sp.tcpLn != nil {
		return sp.tcpLn.Addr().String()
	}
	return ""
}

// BedrockAddr returns the bound Bedrock UDP listener address if active.
func (sp *SleepProxy) BedrockAddr() string {
	if sp.udpConn != nil {
		return sp.udpConn.LocalAddr().String()
	}
	return ""
}

func (sp *SleepProxy) isClosed() bool {
	sp.mu.Lock()
	c := sp.closed
	sp.mu.Unlock()
	return c
}

func (sp *SleepProxy) triggerWake() {
	// Release bound ports synchronously BEFORE launching Minecraft so the booting server can bind cleanly,
	// without calling wg.Wait() from inside a tracked accept/read goroutine.
	sp.closeListeners()
	sp.wakeOnce.Do(func() {
		if sp.cfg.OnWake != nil {
			go sp.cfg.OnWake()
		}
	})
}

func (sp *SleepProxy) serveJava() {
	defer sp.wg.Done()
	for {
		conn, err := sp.tcpLn.Accept()
		if err != nil {
			return
		}
		sp.wg.Add(1)
		go func(c net.Conn) {
			defer sp.wg.Done()
			sp.handleJavaConn(c)
		}(conn)
	}
}

func (sp *SleepProxy) handleJavaConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))

	pktID, payload, err := readMCPacket(conn)
	if err != nil || pktID != 0x00 {
		return
	}

	proto, nextState, ok := parseHandshakePayload(payload)
	if !ok {
		return
	}

	switch nextState {
	case 1:
		// Server List Ping (Status) — answer MOTD without waking the server.
		reqID, _, err := readMCPacket(conn)
		if err != nil || reqID != 0x00 {
			return
		}
		statusPayload := sp.buildJavaStatusJSON(proto)
		if err := writeMCStringPacket(conn, 0x00, statusPayload); err != nil {
			return
		}
		pingID, pingPayload, err := readMCPacket(conn)
		if err == nil && pingID == 0x01 && len(pingPayload) == 8 {
			_ = writeMCRawPacket(conn, 0x01, pingPayload)
		}

	case 2, 3:
		// Login / Transfer attempt — consume Login Start if immediately queued, disconnect cleanly, then wake!
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		_, _, _ = readMCPacket(conn)

		disconnectMsg := map[string]string{
			"text": defaultSleepDisconnect,
		}
		rawMsg, _ := json.Marshal(disconnectMsg)
		_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_ = writeMCStringPacket(conn, 0x00, string(rawMsg))
		_ = conn.Close()

		if !sp.isClosed() {
			sp.triggerWake()
		}
	}
}

func (sp *SleepProxy) buildJavaStatusJSON(clientProto int) string {
	if clientProto <= 0 {
		clientProto = 767
	}
	payload := map[string]any{
		"version": map[string]any{
			"name":     "SekaiLab Sleep",
			"protocol": clientProto,
		},
		"players": map[string]any{
			"max":    sp.cfg.MaxPlayers,
			"online": 0,
			"sample": []map[string]string{
				{
					"name": "§aKatilinca sunucu otomatik uyanir!",
					"id":   "00000000-0000-0000-0000-000000000000",
				},
			},
		},
		"description": map[string]any{
			"text": sp.cfg.SleepMOTD,
		},
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func (sp *SleepProxy) serveBedrock() {
	defer sp.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, remote, err := sp.udpConn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < 17 {
			continue
		}
		pktID := buf[0]
		switch pktID {
		case 0x01, 0x02:
			if n >= 25 && bytes.Equal(buf[9:25], raknetOfflineMagic) {
				pong := sp.buildBedrockPong(buf[1:9])
				_, _ = sp.udpConn.WriteToUDP(pong, remote)
			}
		case 0x05:
			if bytes.Equal(buf[1:17], raknetOfflineMagic) {
				if !sp.isClosed() {
					sp.triggerWake()
				}
				return
			}
		}
	}
}

func (sp *SleepProxy) buildBedrockPong(clientTime []byte) []byte {
	cleanMOTD := strings.ReplaceAll(sp.cfg.SleepMOTD, ";", " ")
	port := sp.cfg.BedrockPort
	if port <= 0 {
		port = 19132
	}
	guid := uint64(0x53656B61694C6162) // "SekaiLab"
	motdStr := fmt.Sprintf(
		"MCPE;%s;748;1.21.50;0;%d;%d;SekaiLab MC Sleep;Survival;1;%d;%d;",
		cleanMOTD, sp.cfg.MaxPlayers, guid, port, port,
	)
	motdBytes := []byte(motdStr)

	out := make([]byte, 1+8+8+16+2+len(motdBytes))
	out[0] = 0x1C
	copy(out[1:9], clientTime[:8])
	binary.BigEndian.PutUint64(out[9:17], guid)
	copy(out[17:33], raknetOfflineMagic)
	binary.BigEndian.PutUint16(out[33:35], uint16(len(motdBytes)))
	copy(out[35:], motdBytes)
	return out
}

func readVarInt(r io.Reader) (int, int, error) {
	var numRead int
	var result int
	var buf [1]byte
	for {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return 0, numRead, err
		}
		val := int(buf[0] & 0x7F)
		result |= val << (7 * numRead)
		numRead++
		if numRead > 5 {
			return 0, numRead, fmt.Errorf("varint too big")
		}
		if (buf[0] & 0x80) == 0 {
			break
		}
	}
	return result, numRead, nil
}

func appendVarInt(dst []byte, v int) []byte {
	u := uint32(v)
	for {
		if (u & ^uint32(0x7F)) == 0 {
			return append(dst, byte(u))
		}
		dst = append(dst, byte((u&0x7F)|0x80))
		u >>= 7
	}
}

func readMCPacket(r io.Reader) (pktID int, payload []byte, err error) {
	pktLen, _, err := readVarInt(r)
	if err != nil {
		return 0, nil, err
	}
	if pktLen <= 0 || pktLen > sleepProxyMaxPacketLen {
		return 0, nil, fmt.Errorf("invalid packet length: %d", pktLen)
	}
	raw := make([]byte, pktLen)
	if _, err := io.ReadFull(r, raw); err != nil {
		return 0, nil, err
	}
	br := bytes.NewReader(raw)
	id, idBytes, err := readVarInt(br)
	if err != nil {
		return 0, nil, err
	}
	return id, raw[idBytes:], nil
}

func writeMCRawPacket(w io.Writer, pktID int, payload []byte) error {
	var body []byte
	body = appendVarInt(body, pktID)
	body = append(body, payload...)

	var frame []byte
	frame = appendVarInt(frame, len(body))
	frame = append(frame, body...)
	_, err := w.Write(frame)
	return err
}

func writeMCStringPacket(w io.Writer, pktID int, s string) error {
	var payload []byte
	payload = appendVarInt(payload, len(s))
	payload = append(payload, s...)
	return writeMCRawPacket(w, pktID, payload)
}

func parseHandshakePayload(payload []byte) (proto int, nextState int, ok bool) {
	br := bytes.NewReader(payload)
	pVer, _, err := readVarInt(br)
	if err != nil {
		return 0, 0, false
	}
	strLen, _, err := readVarInt(br)
	if err != nil || strLen < 0 || strLen > 2048 || br.Len() < strLen+2 {
		return 0, 0, false
	}
	if _, err := br.Seek(int64(strLen+2), io.SeekCurrent); err != nil {
		return 0, 0, false
	}
	next, _, err := readVarInt(br)
	if err != nil {
		return 0, 0, false
	}
	return pVer, next, true
}
