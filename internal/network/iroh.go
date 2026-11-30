package network

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
)

const (
	dumbpipeFallbackTag    = "v0.40.2"
	dumbpipeReleasesAPIFmt = "https://api.github.com/repos/n0-computer/dumbpipe/releases/latest"
)

var dumbpipeLatestAPIURL = dumbpipeReleasesAPIFmt

type irohSignalMsg struct {
	MsgID      string `json:"msgId"`
	Type       string `json:"type"` // "iroh_join_req", "iroh_offer"
	PeerID     string `json:"peerId,omitempty"`
	Ticket     string `json:"ticket,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	JavaPort   int    `json:"javaPort,omitempty"`
}

// IrohManager manages downloading and supervising n0-computer/dumbpipe for relay-first CGNAT bypass (Java TCP).
type IrohManager struct {
	mu      sync.Mutex
	binDir  string
	binPath string
	state   models.IrohState
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	stopSeq uint64
}

func NewIrohManager(binDir string) *IrohManager {
	im := &IrohManager{
		binDir: strings.TrimSpace(binDir),
	}
	im.refreshBinaryPathLocked()
	return im
}

func (im *IrohManager) refreshBinaryPathLocked() {
	if runtime.GOOS != "windows" {
		nativeDir := strings.TrimSpace(os.Getenv("SEKAILAB_NATIVE_LIB_DIR"))
		if nativeDir != "" {
			cand := filepath.Join(nativeDir, "libdumbpipe.so")
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				im.binPath = cand
				im.state.BinaryPath = cand
				im.state.Installed = true
				return
			}
		}
	}

	binName := "dumbpipe"
	if runtime.GOOS == "windows" {
		binName = "dumbpipe.exe"
	}

	if im.binDir != "" {
		localBin := filepath.Join(im.binDir, binName)
		if st, err := os.Stat(localBin); err == nil && !st.IsDir() {
			im.binPath = localBin
			im.state.BinaryPath = localBin
			im.state.Installed = true
			return
		}
		if found, err := exec.LookPath(binName); err == nil {
			im.binPath = found
			im.state.BinaryPath = found
			im.state.Installed = true
			return
		}
		im.binPath = localBin
		im.state.BinaryPath = localBin
		im.state.Installed = false
		return
	}

	if found, err := exec.LookPath(binName); err == nil {
		im.binPath = found
		im.state.BinaryPath = found
		im.state.Installed = true
		return
	}
	im.binPath = ""
	im.state.BinaryPath = ""
	im.state.Installed = false
}

func (im *IrohManager) snapshotLocked() models.IrohState {
	cp := im.state
	if len(im.state.Logs) > 0 {
		cp.Logs = append([]string(nil), im.state.Logs...)
	}
	return cp
}

func (im *IrohManager) Status() models.IrohState {
	im.mu.Lock()
	defer im.mu.Unlock()
	if !im.state.Installed {
		im.refreshBinaryPathLocked()
	}
	return im.snapshotLocked()
}

func matchDumbpipeArchive(version, goos, goarch string) (archiveName, innerBin string, isZip bool, err error) {
	v := strings.TrimSpace(version)
	if v == "" {
		v = dumbpipeFallbackTag
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}

	switch goos {
	case "windows":
		if goarch != "amd64" {
			return "", "", false, fmt.Errorf("desteklenmeyen Windows mimarisi (dumbpipe): %s", goarch)
		}
		return fmt.Sprintf("dumbpipe-%s-windows-x86_64.zip", v), "dumbpipe.exe", true, nil
	case "linux", "android":
		switch goarch {
		case "amd64":
			return fmt.Sprintf("dumbpipe-%s-linux-x86_64.tar.gz", v), "dumbpipe", false, nil
		case "arm64":
			return fmt.Sprintf("dumbpipe-%s-linux-aarch64.tar.gz", v), "dumbpipe", false, nil
		default:
			return "", "", false, fmt.Errorf("desteklenmeyen Linux/Android mimarisi (dumbpipe): %s", goarch)
		}
	default:
		return "", "", false, fmt.Errorf("desteklenmeyen isletim sistemi (dumbpipe): %s/%s", goos, goarch)
	}
}

func fetchLatestDumbpipeTag(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dumbpipeLatestAPIURL, nil)
	if err != nil {
		return dumbpipeFallbackTag
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return dumbpipeFallbackTag
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return dumbpipeFallbackTag
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&payload); err != nil {
		return dumbpipeFallbackTag
	}
	tag := strings.TrimSpace(payload.TagName)
	if tag == "" {
		return dumbpipeFallbackTag
	}
	return tag
}

// Install downloads and unpacks the official n0-computer/dumbpipe binary into binDir.
func (im *IrohManager) Install(ctx context.Context) (models.IrohState, error) {
	im.mu.Lock()
	if im.binDir == "" {
		im.mu.Unlock()
		return im.Status(), fmt.Errorf("dumbpipe kurulum dizini tanimli degil")
	}
	binDir := im.binDir
	im.mu.Unlock()

	if err := os.MkdirAll(binDir, 0755); err != nil {
		return im.Status(), err
	}

	tag := fetchLatestDumbpipeTag(ctx)
	archiveName, innerBin, isZip, err := matchDumbpipeArchive(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return im.Status(), err
	}

	downloadURL := fmt.Sprintf("https://github.com/n0-computer/dumbpipe/releases/download/%s/%s", tag, archiveName)
	tmpArchive := filepath.Join(binDir, archiveName+".download")
	destBin := filepath.Join(binDir, innerBin)

	if err := downloadFileHTTP(ctx, downloadURL, tmpArchive, 90*time.Second); err != nil {
		// Retry fallback pinned release tag if latest release asset layout differed
		if tag != dumbpipeFallbackTag {
			tag = dumbpipeFallbackTag
			archiveName, innerBin, isZip, err = matchDumbpipeArchive(tag, runtime.GOOS, runtime.GOARCH)
			if err == nil {
				downloadURL = fmt.Sprintf("https://github.com/n0-computer/dumbpipe/releases/download/%s/%s", tag, archiveName)
				tmpArchive = filepath.Join(binDir, archiveName+".download")
				destBin = filepath.Join(binDir, innerBin)
				err = downloadFileHTTP(ctx, downloadURL, tmpArchive, 90*time.Second)
			}
		}
		if err != nil {
			_ = os.Remove(tmpArchive)
			return im.Status(), fmt.Errorf("dumbpipe indirilemedi: %w", err)
		}
	}
	defer os.Remove(tmpArchive)

	if err := extractPortwarpBinary(tmpArchive, destBin, innerBin, isZip); err != nil {
		return im.Status(), fmt.Errorf("dumbpipe cikarilamadi: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(destBin, 0755)
	}

	im.mu.Lock()
	im.binPath = destBin
	im.state.BinaryPath = destBin
	im.state.Installed = true
	im.state.LastError = ""
	st := im.snapshotLocked()
	im.mu.Unlock()
	return st, nil
}

func isDumbpipeTicketChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func looksLikeDumbpipeTicket(tok string) bool {
	cleaned := strings.TrimSpace(strings.Trim(tok, "\"'`,.;()[]<>"))
	if len(cleaned) < 32 {
		return false
	}
	low := strings.ToLower(cleaned)
	if !strings.HasPrefix(low, "endpoint") && !strings.HasPrefix(low, "node") {
		return false
	}
	for _, r := range cleaned {
		if !isDumbpipeTicketChar(r) {
			return false
		}
	}
	return true
}

func extractDumbpipeTicket(line string) string {
	fields := strings.FieldsFunc(line, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '=' || r == ':'
	})
	for _, field := range fields {
		cand := strings.Trim(field, "\"'`,.;()[]<>")
		if looksLikeDumbpipeTicket(cand) {
			return cand
		}
	}
	return ""
}

func deriveIrohSignaling(roomCode string) (string, [32]byte) {
	topicSum := sha256.Sum256([]byte("sekailab-iroh-topic-v1:" + roomCode))
	aesKey := sha256.Sum256([]byte("sekailab-iroh-aes-v1:" + roomCode))
	return hex.EncodeToString(topicSum[:]), aesKey
}

func serveIrohSignalingLoop(
	ctx context.Context,
	bus p2pSignalBus,
	topicHash string,
	aesKey [32]byte,
	ticket string,
	serverName string,
	javaPort int,
) {
	ch, err := bus.Subscribe(ctx, topicHash)
	if err != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case encMsg, ok := <-ch:
			if !ok {
				return
			}
			plain, err := decryptSignal(aesKey, encMsg)
			if err != nil {
				continue
			}
			var msg irohSignalMsg
			if json.Unmarshal(plain, &msg) != nil || msg.Type != "iroh_join_req" || msg.PeerID == "" {
				continue
			}
			reply := irohSignalMsg{
				MsgID:      randomHex(6),
				Type:       "iroh_offer",
				PeerID:     msg.PeerID,
				Ticket:     ticket,
				ServerName: serverName,
				JavaPort:   javaPort,
			}
			if raw, mErr := json.Marshal(reply); mErr == nil {
				if enc, eErr := encryptSignal(aesKey, raw); eErr == nil {
					_ = bus.Publish(ctx, topicHash, enc)
				}
			}
		}
	}
}

func exchangeIrohTicketViaBus(ctx context.Context, bus p2pSignalBus, roomCode string) (ticket, serverName string, err error) {
	normCode, err := NormalizeRoomCode(roomCode)
	if err != nil {
		return "", "", err
	}
	topicHash, aesKey := deriveIrohSignaling(normCode)
	ch, err := bus.Subscribe(ctx, topicHash)
	if err != nil {
		return "", "", fmt.Errorf("Iroh oda kodu sorgulanamadi: %w", err)
	}

	peerID := randomHex(8)
	reqMsg := irohSignalMsg{
		MsgID:  randomHex(6),
		Type:   "iroh_join_req",
		PeerID: peerID,
	}
	raw, err := json.Marshal(reqMsg)
	if err != nil {
		return "", "", err
	}
	enc, err := encryptSignal(aesKey, raw)
	if err != nil {
		return "", "", err
	}

	pubCtx, cancelPub := context.WithCancel(ctx)
	defer cancelPub()
	go func() {
		_ = bus.Publish(pubCtx, topicHash, enc)
		tk := time.NewTicker(1500 * time.Millisecond)
		defer tk.Stop()
		for i := 0; i < 6; i++ {
			select {
			case <-pubCtx.Done():
				return
			case <-tk.C:
				_ = bus.Publish(pubCtx, topicHash, enc)
			}
		}
	}()

	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-timer.C:
			return "", "", fmt.Errorf("Iroh oda kodu bulunamadi veya yanit vermedi (%s)", normCode)
		case encResp, ok := <-ch:
			if !ok {
				return "", "", errors.New("Iroh sinyal kanali kapandi")
			}
			plain, dErr := decryptSignal(aesKey, encResp)
			if dErr != nil {
				continue
			}
			var msg irohSignalMsg
			if json.Unmarshal(plain, &msg) != nil || msg.Type != "iroh_offer" || msg.PeerID != peerID {
				continue
			}
			if strings.TrimSpace(msg.Ticket) == "" {
				continue
			}
			name := strings.TrimSpace(msg.ServerName)
			if name == "" {
				name = "SekaiLab MC"
			}
			return strings.TrimSpace(msg.Ticket), name, nil
		}
	}
}

func (im *IrohManager) appendLogLocked(line string) {
	clean := strings.TrimSpace(line)
	if clean == "" {
		return
	}
	im.state.Logs = append(im.state.Logs, clean)
	if len(im.state.Logs) > 80 {
		im.state.Logs = im.state.Logs[len(im.state.Logs)-80:]
	}
}

// StartHost exposes a local Java TCP port over Iroh/dumbpipe and publishes an 8-character room code.
func (im *IrohManager) StartHost(localPort int, serverName string) (models.IrohState, error) {
	return im.startHostWithBus(localPort, serverName, nil)
}

func (im *IrohManager) startHostWithBus(localPort int, serverName string, bus p2pSignalBus) (models.IrohState, error) {
	_ = im.Stop()

	if localPort <= 0 {
		localPort = 25565
	}
	if strings.TrimSpace(serverName) == "" {
		serverName = "SekaiLab MC"
	}

	im.mu.Lock()
	im.refreshBinaryPathLocked()
	if !im.state.Installed {
		_, err := func() (models.IrohState, error) {
			im.mu.Unlock()
			st, iErr := im.Install(context.Background())
			im.mu.Lock()
			return st, iErr
		}()
		if err != nil {
			im.state.LastError = err.Error()
			st := im.snapshotLocked()
			im.mu.Unlock()
			return st, err
		}
	}
	binPath := im.binPath
	roomCode := GenerateRoomCode()
	ctx, cancel := context.WithCancel(context.Background())
	im.stopSeq++
	seq := im.stopSeq
	im.cancel = cancel
	im.state.Running = true
	im.state.Mode = "host"
	im.state.RoomCode = roomCode
	im.state.Ticket = ""
	im.state.LocalPort = localPort
	im.state.LocalAddr = fmt.Sprintf("127.0.0.1:%d", localPort)
	im.state.LastError = ""
	im.state.Logs = nil
	im.mu.Unlock()

	cmd := exec.CommandContext(ctx, binPath, "listen-tcp", "--host", fmt.Sprintf("127.0.0.1:%d", localPort))
	configurePlayitWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = im.Stop()
		return im.Status(), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = im.Stop()
		return im.Status(), err
	}
	if err := cmd.Start(); err != nil {
		im.mu.Lock()
		if im.stopSeq == seq {
			im.state.Running = false
			im.state.Mode = ""
			im.state.LastError = err.Error()
		}
		st := im.snapshotLocked()
		im.mu.Unlock()
		return st, fmt.Errorf("dumbpipe baslatilamadi: %w", err)
	}

	im.mu.Lock()
	if im.stopSeq != seq {
		im.mu.Unlock()
		_ = cmd.Process.Kill()
		return im.Status(), errors.New("Iroh host iptal edildi")
	}
	im.cmd = cmd
	im.mu.Unlock()

	ticketCh := make(chan string, 1)
	var ticketOnce sync.Once
	scanStream := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			im.mu.Lock()
			if im.stopSeq == seq {
				im.appendLogLocked(line)
			}
			im.mu.Unlock()
			if t := extractDumbpipeTicket(line); t != "" {
				ticketOnce.Do(func() {
					ticketCh <- t
				})
			}
		}
	}
	go scanStream(stdout)
	go scanStream(stderr)

	exitCh := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		exitCh <- waitErr
		im.mu.Lock()
		if im.stopSeq == seq {
			im.state.Running = false
			im.state.Mode = ""
			if waitErr != nil && ctx.Err() == nil {
				im.state.LastError = fmt.Sprintf("dumbpipe kapandi: %v", waitErr)
			}
		}
		im.mu.Unlock()
	}()

	var ticket string
	select {
	case ticket = <-ticketCh:
	case wErr := <-exitCh:
		_ = im.Stop()
		if wErr == nil {
			wErr = errors.New("dumbpipe cikis yapti")
		}
		return im.Status(), fmt.Errorf("dumbpipe bilet uretemedi: %w", wErr)
	case <-time.After(14 * time.Second):
		_ = im.Stop()
		return im.Status(), errors.New("dumbpipe baglanti bileti zaman asimina ugradi")
	}

	if bus == nil {
		bus = newDefaultSignalBus()
	}
	topicHash, aesKey := deriveIrohSignaling(roomCode)
	go serveIrohSignalingLoop(ctx, bus, topicHash, aesKey, ticket, serverName, localPort)

	im.mu.Lock()
	if im.stopSeq == seq {
		im.state.Ticket = ticket
		im.state.RoomCode = roomCode
	}
	st := im.snapshotLocked()
	im.mu.Unlock()
	return st, nil
}

func pickFreeLocalTCPPort(preferred int) (int, error) {
	ln, err := listenLocalTCPWithFallback(preferred)
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

// StartJoin connects to an Iroh/dumbpipe host using an 8-character room code or raw dumbpipe ticket.
func (im *IrohManager) StartJoin(ticketOrCode string, preferredPort int) (models.IrohState, error) {
	return im.startJoinWithBus(ticketOrCode, preferredPort, nil, false)
}

func (im *IrohManager) startJoinWithBus(ticketOrCode string, preferredPort int, bus p2pSignalBus, disableLAN bool) (models.IrohState, error) {
	_ = im.Stop()

	rawInput := strings.TrimSpace(ticketOrCode)
	if rawInput == "" {
		return im.Status(), errors.New("Iroh oda kodu veya baglanti bileti gerekli")
	}

	im.mu.Lock()
	im.refreshBinaryPathLocked()
	if !im.state.Installed {
		im.mu.Unlock()
		if _, err := im.Install(context.Background()); err != nil {
			im.mu.Lock()
			im.state.LastError = err.Error()
			st := im.snapshotLocked()
			im.mu.Unlock()
			return st, err
		}
		im.mu.Lock()
	}
	binPath := im.binPath
	im.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	im.mu.Lock()
	im.stopSeq++
	seq := im.stopSeq
	im.cancel = cancel
	im.state.Running = true
	im.state.Mode = "join"
	im.state.LastError = ""
	im.state.Logs = nil
	im.mu.Unlock()

	ticket := rawInput
	roomCode := ""
	serverName := "SekaiLab MC"
	if !looksLikeDumbpipeTicket(rawInput) {
		normCode, err := NormalizeRoomCode(rawInput)
		if err != nil {
			_ = im.Stop()
			return im.Status(), fmt.Errorf("gecersiz Iroh oda kodu veya bilet: %w", err)
		}
		roomCode = normCode
		if bus == nil {
			bus = newDefaultSignalBus()
		}
		resolvedTicket, resolvedName, err := exchangeIrohTicketViaBus(ctx, bus, roomCode)
		if err != nil {
			_ = im.Stop()
			im.mu.Lock()
			im.state.LastError = err.Error()
			st := im.snapshotLocked()
			im.mu.Unlock()
			return st, err
		}
		ticket = resolvedTicket
		serverName = resolvedName
	}

	localPort, err := pickFreeLocalTCPPort(preferredPort)
	if err != nil {
		_ = im.Stop()
		return im.Status(), fmt.Errorf("yerel port acilamadi: %w", err)
	}
	localAddr := fmt.Sprintf("127.0.0.1:%d", localPort)

	cmd := exec.CommandContext(ctx, binPath, "connect-tcp", "--addr", localAddr, ticket)
	configurePlayitWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = im.Stop()
		return im.Status(), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = im.Stop()
		return im.Status(), err
	}
	if err := cmd.Start(); err != nil {
		_ = im.Stop()
		im.mu.Lock()
		im.state.LastError = err.Error()
		st := im.snapshotLocked()
		im.mu.Unlock()
		return st, fmt.Errorf("dumbpipe istemcisi baslatilamadi: %w", err)
	}

	im.mu.Lock()
	if im.stopSeq != seq {
		im.mu.Unlock()
		_ = cmd.Process.Kill()
		return im.Status(), errors.New("Iroh baglantisi iptal edildi")
	}
	im.cmd = cmd
	im.state.Ticket = ticket
	im.state.RoomCode = roomCode
	im.state.LocalPort = localPort
	im.state.LocalAddr = localAddr
	im.mu.Unlock()

	scanStream := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			im.mu.Lock()
			if im.stopSeq == seq {
				im.appendLogLocked(line)
			}
			im.mu.Unlock()
		}
	}
	go scanStream(stdout)
	go scanStream(stderr)

	go func() {
		waitErr := cmd.Wait()
		im.mu.Lock()
		if im.stopSeq == seq {
			im.state.Running = false
			im.state.Mode = ""
			if waitErr != nil && ctx.Err() == nil {
				im.state.LastError = fmt.Sprintf("dumbpipe baglantisi koptu: %v", waitErr)
			}
		}
		im.mu.Unlock()
	}()

	if !disableLAN {
		go engine.RunJavaLANBroadcaster(ctx, "SekaiLab Iroh - "+serverName, localPort, nil, "")
	}

	return im.Status(), nil
}

// Stop terminates any active dumbpipe subprocess and resets active session state.
func (im *IrohManager) Stop() error {
	im.mu.Lock()
	im.stopSeq++
	cancel := im.cancel
	cmd := im.cmd
	im.cancel = nil
	im.cmd = nil
	im.state.Running = false
	im.state.Mode = ""
	im.state.Ticket = ""
	im.state.RoomCode = ""
	im.state.LocalAddr = ""
	im.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return nil
}
