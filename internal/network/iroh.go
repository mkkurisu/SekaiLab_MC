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
	dpipeLatestReleaseAPIURL = "https://api.github.com/repos/mkkurisu/D-Pipe/releases/latest"
	dpipeReleasesListAPIURL  = "https://api.github.com/repos/mkkurisu/D-Pipe/releases?per_page=10"
)

var (
	dpipeLatestAPIURL = dpipeLatestReleaseAPIURL
	dpipeListAPIURL   = dpipeReleasesListAPIURL
)

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubReleasePayload struct {
	TagName    string               `json:"tag_name"`
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Assets     []githubReleaseAsset `json:"assets"`
}

type irohSignalMsg struct {
	MsgID       string `json:"msgId"`
	Type        string `json:"type"` // "iroh_join_req", "iroh_offer"
	PeerID      string `json:"peerId,omitempty"`
	Ticket      string `json:"ticket,omitempty"`
	ServerName  string `json:"serverName,omitempty"`
	WantJava    *bool  `json:"wantJava,omitempty"`
	WantBedrock *bool  `json:"wantBedrock,omitempty"`
	JavaPort    int    `json:"javaPort,omitempty"`
	BedrockPort int    `json:"bedrockPort,omitempty"`
}

type irohOfferInfo struct {
	Ticket      string
	ServerName  string
	WantJava    bool
	WantBedrock bool
	JavaPort    int
	BedrockPort int
}

// IrohHostOptions configures dual-protocol D-Pipe hosting for Java, Bedrock, or Cross-Play servers.
type IrohHostOptions struct {
	WantJava    bool
	WantBedrock bool
	JavaPort    int
	BedrockPort int
	ServerName  string
}

// IrohJoinOptions configures dual-protocol D-Pipe joining via room code or raw ticket.
type IrohJoinOptions struct {
	TicketOrCode         string
	PreferredJavaPort    int
	PreferredBedrockPort int
	WantJava             *bool
	WantBedrock          *bool
}

type dpipeNDJSONEvent struct {
	Type        string `json:"type"`
	Ticket      string `json:"ticket,omitempty"`
	EndpointID  string `json:"endpoint_id,omitempty"`
	ShortTicket string `json:"short_ticket,omitempty"`
	TCP         string `json:"tcp,omitempty"`
	UDP         string `json:"udp,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Peers       int    `json:"peers,omitempty"`
	RttMs       *int   `json:"rtt_ms,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Attempt     int    `json:"attempt,omitempty"`
	BackoffMs   int64  `json:"backoff_ms,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Message     string `json:"message,omitempty"`
}

// IrohManager manages downloading and supervising mkkurisu/D-Pipe for relay-first CGNAT bypass (Java TCP + Bedrock UDP).
type IrohManager struct {
	mu      sync.Mutex
	binDir  string
	binPath string
	state   models.IrohState
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	doneCh  chan struct{}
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
			for _, name := range []string{"libdpipe.so", "libdumbpipe.so"} {
				cand := filepath.Join(nativeDir, name)
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					im.binPath = cand
					im.state.BinaryPath = cand
					im.state.Installed = true
					return
				}
			}
		}
	}

	binName := "d-pipe"
	if runtime.GOOS == "windows" {
		binName = "d-pipe.exe"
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
	if im.state.RttMs != nil {
		v := *im.state.RttMs
		cp.RttMs = &v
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

func detectDPipeTargetOS() string {
	if runtime.GOOS == "linux" {
		if strings.EqualFold(strings.TrimSpace(os.Getenv("SEKAILAB_PLATFORM")), "android") ||
			strings.TrimSpace(os.Getenv("SEKAILAB_NATIVE_LIB_DIR")) != "" {
			return "android"
		}
	}
	return runtime.GOOS
}

func matchDPipeArchive(goos, goarch string) (archiveName, innerBin string, isZip bool, err error) {
	switch goos {
	case "windows":
		if goarch != "amd64" {
			return "", "", false, fmt.Errorf("desteklenmeyen Windows mimarisi (D-Pipe): %s", goarch)
		}
		return "d-pipe-x86_64-pc-windows-msvc.zip", "d-pipe.exe", true, nil
	case "linux":
		if goarch != "amd64" {
			return "", "", false, fmt.Errorf("desteklenmeyen Linux mimarisi (D-Pipe): %s", goarch)
		}
		return "d-pipe-x86_64-unknown-linux-gnu.tar.gz", "d-pipe", false, nil
	case "android":
		if goarch != "arm64" {
			return "", "", false, fmt.Errorf("desteklenmeyen Android mimarisi (D-Pipe): %s", goarch)
		}
		return "d-pipe-aarch64-linux-android.tar.gz", "d-pipe", false, nil
	default:
		return "", "", false, fmt.Errorf("desteklenmeyen isletim sistemi (D-Pipe): %s/%s", goos, goarch)
	}
}

func findAssetURL(assets []githubReleaseAsset, archiveName string) string {
	for _, a := range assets {
		if strings.EqualFold(strings.TrimSpace(a.Name), archiveName) {
			if dl := strings.TrimSpace(a.BrowserDownloadURL); dl != "" {
				return dl
			}
		}
	}
	return ""
}

func fetchDPipeReleaseAsset(ctx context.Context, archiveName string) (downloadURL, tagName string, err error) {
	client := &http.Client{Timeout: 12 * time.Second}
	doGitHubGet := func(urlStr string) (*http.Response, error) {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
		req.Header.Set("Accept", "application/vnd.github+json")
		return client.Do(req)
	}

	resp, err := doGitHubGet(dpipeLatestAPIURL)
	if err != nil {
		return "", "", fmt.Errorf("D-Pipe surumu sorgulanamadi: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var latest githubReleasePayload
		dErr := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&latest)
		_ = resp.Body.Close()
		if dErr == nil && !latest.Draft {
			if dl := findAssetURL(latest.Assets, archiveName); dl != "" {
				return dl, strings.TrimSpace(latest.TagName), nil
			}
		}
	} else {
		status := resp.StatusCode
		_ = resp.Body.Close()
		if status != http.StatusNotFound {
			return "", "", fmt.Errorf("D-Pipe surumu alinamadi: HTTP %d", status)
		}
	}

	// Fallback to /releases?per_page=10 (handles repos with pre-releases only or missing asset in latest)
	listResp, err := doGitHubGet(dpipeListAPIURL)
	if err != nil {
		return "", "", fmt.Errorf("D-Pipe surum listesi alinamadi: %w", err)
	}
	defer listResp.Body.Close()
	if listResp.StatusCode < 200 || listResp.StatusCode >= 300 {
		return "", "", fmt.Errorf("D-Pipe surum listesi hatasi: HTTP %d", listResp.StatusCode)
	}

	var releases []githubReleasePayload
	if err := json.NewDecoder(io.LimitReader(listResp.Body, 1024*1024)).Decode(&releases); err != nil {
		return "", "", fmt.Errorf("D-Pipe surum yaniti cozumlenemedi: %w", err)
	}
	for _, rel := range releases {
		if rel.Draft || len(rel.Assets) == 0 {
			continue
		}
		if dl := findAssetURL(rel.Assets, archiveName); dl != "" {
			return dl, strings.TrimSpace(rel.TagName), nil
		}
	}
	return "", "", fmt.Errorf("D-Pipe surumlerinde %s paketi bulunamadi", archiveName)
}

// Install downloads and unpacks the mkkurisu/D-Pipe binary into binDir.
func (im *IrohManager) Install(ctx context.Context) (models.IrohState, error) {
	im.mu.Lock()
	if im.binDir == "" {
		im.mu.Unlock()
		return im.Status(), fmt.Errorf("D-Pipe kurulum dizini tanimli degil")
	}
	binDir := im.binDir
	im.mu.Unlock()

	if err := os.MkdirAll(binDir, 0755); err != nil {
		return im.Status(), err
	}

	archiveName, innerBin, isZip, err := matchDPipeArchive(detectDPipeTargetOS(), runtime.GOARCH)
	if err != nil {
		return im.Status(), err
	}

	downloadURL, _, err := fetchDPipeReleaseAsset(ctx, archiveName)
	if err != nil {
		return im.Status(), err
	}

	tmpArchive := filepath.Join(binDir, archiveName+".download")
	destBin := filepath.Join(binDir, innerBin)

	if err := downloadFileHTTP(ctx, downloadURL, tmpArchive, 90*time.Second); err != nil {
		_ = os.Remove(tmpArchive)
		return im.Status(), fmt.Errorf("D-Pipe indirilemedi: %w", err)
	}
	defer os.Remove(tmpArchive)

	if err := extractPortwarpBinary(tmpArchive, destBin, innerBin, isZip); err != nil {
		return im.Status(), fmt.Errorf("D-Pipe cikarilamadi: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(destBin, 0o755)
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

func normalizeIrohHostOptions(opts IrohHostOptions) IrohHostOptions {
	if !opts.WantJava && !opts.WantBedrock {
		if opts.BedrockPort > 0 && opts.JavaPort <= 0 {
			opts.WantBedrock = true
		} else {
			opts.WantJava = true
		}
	}
	if opts.WantJava {
		if opts.JavaPort <= 0 {
			opts.JavaPort = 25565
		}
	} else {
		opts.JavaPort = 0
	}
	if opts.WantBedrock {
		if opts.BedrockPort <= 0 {
			opts.BedrockPort = 19132
		}
	} else {
		opts.BedrockPort = 0
	}
	if strings.TrimSpace(opts.ServerName) == "" {
		opts.ServerName = "SekaiLab MC"
	} else {
		opts.ServerName = strings.TrimSpace(opts.ServerName)
	}
	return opts
}

func buildDPipeHostArgs(opts IrohHostOptions) ([]string, error) {
	opts = normalizeIrohHostOptions(opts)
	if !opts.WantJava && !opts.WantBedrock {
		return nil, errors.New("en az bir protokol (Java TCP veya Bedrock UDP) secilmelidir")
	}
	args := []string{"listen-dual"}
	if opts.WantJava {
		args = append(args, "--tcp", fmt.Sprintf("127.0.0.1:%d", opts.JavaPort))
	}
	if opts.WantBedrock {
		args = append(args, "--udp", fmt.Sprintf("127.0.0.1:%d", opts.BedrockPort))
	}
	args = append(args, "--json")
	return args, nil
}

func buildDPipeJoinArgs(ticket string, localTCPPort, localUDPPort int, wantJava, wantBedrock bool) ([]string, error) {
	cleanTicket := strings.TrimSpace(ticket)
	if cleanTicket == "" {
		return nil, errors.New("D-Pipe baglanti bileti gerekli")
	}
	if !wantJava && !wantBedrock {
		return nil, errors.New("en az bir protokol (Java TCP veya Bedrock UDP) etkin olmalidir")
	}
	args := []string{"connect-dual", cleanTicket}
	if wantJava {
		if localTCPPort <= 0 {
			return nil, errors.New("gecerli yerel TCP portu gerekli")
		}
		args = append(args, "--tcp", fmt.Sprintf("127.0.0.1:%d", localTCPPort))
	}
	if wantBedrock {
		if localUDPPort <= 0 {
			return nil, errors.New("gecerli yerel UDP portu gerekli")
		}
		args = append(args, "--udp", fmt.Sprintf("127.0.0.1:%d", localUDPPort))
	}
	args = append(args, "--json")
	return args, nil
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
	offer irohOfferInfo,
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
			wj := offer.WantJava
			wb := offer.WantBedrock
			reply := irohSignalMsg{
				MsgID:       randomHex(6),
				Type:        "iroh_offer",
				PeerID:      msg.PeerID,
				Ticket:      offer.Ticket,
				ServerName:  offer.ServerName,
				WantJava:    &wj,
				WantBedrock: &wb,
				JavaPort:    offer.JavaPort,
				BedrockPort: offer.BedrockPort,
			}
			if raw, mErr := json.Marshal(reply); mErr == nil {
				if enc, eErr := encryptSignal(aesKey, raw); eErr == nil {
					_ = bus.Publish(ctx, topicHash, enc)
				}
			}
		}
	}
}

func decodeIrohOfferMsg(msg irohSignalMsg) irohOfferInfo {
	name := strings.TrimSpace(msg.ServerName)
	if name == "" {
		name = "SekaiLab MC"
	}
	var wantJava, wantBedrock bool
	if msg.WantJava != nil || msg.WantBedrock != nil {
		if msg.WantJava != nil {
			wantJava = *msg.WantJava
		}
		if msg.WantBedrock != nil {
			wantBedrock = *msg.WantBedrock
		}
	} else if msg.BedrockPort > 0 && msg.JavaPort <= 0 {
		wantJava = false
		wantBedrock = true
	} else {
		// Legacy offer without explicit flags defaults to Java TCP
		wantJava = true
		wantBedrock = false
	}
	if !wantJava && !wantBedrock {
		wantJava = true
	}
	return irohOfferInfo{
		Ticket:      strings.TrimSpace(msg.Ticket),
		ServerName:  name,
		WantJava:    wantJava,
		WantBedrock: wantBedrock,
		JavaPort:    msg.JavaPort,
		BedrockPort: msg.BedrockPort,
	}
}

func exchangeIrohOfferViaBus(ctx context.Context, bus p2pSignalBus, roomCode string) (irohOfferInfo, error) {
	normCode, err := NormalizeRoomCode(roomCode)
	if err != nil {
		return irohOfferInfo{}, err
	}
	topicHash, aesKey := deriveIrohSignaling(normCode)
	ch, err := bus.Subscribe(ctx, topicHash)
	if err != nil {
		return irohOfferInfo{}, fmt.Errorf("Iroh oda kodu sorgulanamadi: %w", err)
	}

	peerID := randomHex(8)
	reqMsg := irohSignalMsg{
		MsgID:  randomHex(6),
		Type:   "iroh_join_req",
		PeerID: peerID,
	}
	raw, err := json.Marshal(reqMsg)
	if err != nil {
		return irohOfferInfo{}, err
	}
	enc, err := encryptSignal(aesKey, raw)
	if err != nil {
		return irohOfferInfo{}, err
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
			return irohOfferInfo{}, ctx.Err()
		case <-timer.C:
			return irohOfferInfo{}, fmt.Errorf("Iroh oda kodu bulunamadi veya yanit vermedi (%s)", normCode)
		case encResp, ok := <-ch:
			if !ok {
				return irohOfferInfo{}, errors.New("Iroh sinyal kanali kapandi")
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
			return decodeIrohOfferMsg(msg), nil
		}
	}
}

func appendLogToState(state *models.IrohState, line string) {
	clean := strings.TrimSpace(line)
	if clean == "" {
		return
	}
	state.Logs = append(state.Logs, clean)
	if len(state.Logs) > 80 {
		state.Logs = state.Logs[len(state.Logs)-80:]
	}
}

func (im *IrohManager) appendLogLocked(line string) {
	appendLogToState(&im.state, line)
}

func setEnvDefault(env []string, key, val string, force bool) []string {
	if strings.TrimSpace(key) == "" || strings.TrimSpace(val) == "" {
		return env
	}
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			cur := strings.TrimSpace(strings.TrimPrefix(kv, prefix))
			if cur != "" && !force {
				return env
			}
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func getEnvFromSlice(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(kv, prefix))
		}
	}
	return ""
}

func buildDPipeEnv() []string {
	env := append([]string(nil), os.Environ()...)
	env = setEnvDefault(env, "RUST_BACKTRACE", "1", false)

	homeFallback := ""
	if h, err := os.UserHomeDir(); err == nil && strings.TrimSpace(h) != "" {
		homeFallback = h
	}
	if homeFallback == "" {
		homeFallback = os.TempDir()
	}
	env = setEnvDefault(env, "HOME", homeFallback, false)
	env = setEnvDefault(env, "TMPDIR", os.TempDir(), false)

	if detectDPipeTargetOS() == "android" {
		if getEnvFromSlice(env, "SSL_CERT_FILE") == "" {
			var candidates []string
			if tmpDir := getEnvFromSlice(env, "TMPDIR"); tmpDir != "" {
				candidates = append(candidates, filepath.Join(filepath.Dir(tmpDir), "cacerts.pem"))
			}
			if dataDir := getEnvFromSlice(env, "SEKAILAB_DATA_DIR"); dataDir != "" {
				candidates = append(candidates, filepath.Join(filepath.Dir(dataDir), "cacerts.pem"))
			}
			for _, cand := range candidates {
				if st, err := os.Stat(cand); err == nil && !st.IsDir() && st.Size() > 0 {
					env = setEnvDefault(env, "SSL_CERT_FILE", cand, true)
					break
				}
			}
		}
		if getEnvFromSlice(env, "SSL_CERT_DIR") == "" {
			var dirs []string
			for _, p := range []string{
				"/apex/com.android.conscrypt/cacerts",
				"/system/etc/security/cacerts",
				"/data/misc/user/0/cacerts-added",
				"/data/misc/keychain/certs-added",
			} {
				if entries, err := os.ReadDir(p); err == nil && len(entries) > 0 {
					dirs = append(dirs, p)
				}
			}
			if len(dirs) > 0 {
				env = setEnvDefault(env, "SSL_CERT_DIR", strings.Join(dirs, ":"), true)
			}
		}
	}
	return env
}

func summarizeDPipeStderr(stderrLines, fallbackLogs []string) string {
	src := stderrLines
	if len(src) == 0 {
		src = fallbackLogs
	}
	if len(src) == 0 {
		return ""
	}
	var panicLines []string
	var nonEmpty []string
	for _, raw := range src {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			continue
		}
		nonEmpty = append(nonEmpty, clean)
		low := strings.ToLower(clean)
		if strings.Contains(low, "panicked at") ||
			strings.Contains(low, "thread '") ||
			strings.Contains(low, "error:") ||
			strings.Contains(low, "fatal") ||
			strings.Contains(low, "abort") ||
			strings.Contains(low, "caused by") {
			panicLines = append(panicLines, clean)
		}
	}
	chosen := panicLines
	if len(chosen) == 0 {
		chosen = nonEmpty
	}
	if len(chosen) == 0 {
		return ""
	}
	if len(chosen) > 3 {
		chosen = chosen[len(chosen)-3:]
	}
	summary := strings.Join(chosen, " | ")
	const maxLen = 320
	if len(summary) > maxLen {
		summary = summary[:maxLen-3] + "..."
	}
	return summary
}

func applyDPipeEvent(state *models.IrohState, line string) (eventType, ticket string, handled bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "{") {
		return "", extractDumbpipeTicket(line), false
	}
	var ev dpipeNDJSONEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil || ev.Type == "" {
		return "", extractDumbpipeTicket(line), false
	}

	switch ev.Type {
	case "ticket":
		t := strings.TrimSpace(ev.Ticket)
		if t == "" {
			t = strings.TrimSpace(ev.ShortTicket)
		}
		if t != "" {
			state.Ticket = t
		}
		return "ticket", t, true

	case "listening":
		var parts []string
		if tcp := strings.TrimSpace(ev.TCP); tcp != "" {
			state.LocalAddr = tcp
			parts = append(parts, "tcp="+tcp)
		}
		if udp := strings.TrimSpace(ev.UDP); udp != "" {
			state.LocalBedrockAddr = udp
			parts = append(parts, "udp="+udp)
		}
		if len(parts) > 0 {
			appendLogToState(state, "listening "+strings.Join(parts, " "))
		}
		return "listening", "", true

	case "status":
		if mode := strings.TrimSpace(ev.Mode); mode != "" {
			state.ConnectionMode = mode
		}
		state.Peers = ev.Peers
		if ev.RttMs != nil {
			v := *ev.RttMs
			state.RttMs = &v
		} else {
			state.RttMs = nil
		}
		state.Reconnecting = false
		state.ReconnectReason = ""
		return "status", "", true

	case "reconnecting":
		reason := strings.TrimSpace(ev.Reason)
		state.Reconnecting = true
		state.ReconnectReason = reason
		state.ConnectionMode = "connecting"
		proto := strings.TrimSpace(ev.Protocol)
		if proto == "" {
			proto = "tunnel"
		}
		msg := fmt.Sprintf("reconnecting (%s #%d, %dms): %s", proto, ev.Attempt, ev.BackoffMs, reason)
		appendLogToState(state, msg)
		return "reconnecting", "", true

	case "error":
		msg := strings.TrimSpace(ev.Message)
		if msg != "" {
			state.LastError = msg
			appendLogToState(state, "error: "+msg)
		}
		return "error", "", true

	default:
		return ev.Type, "", false
	}
}

// StartHost exposes a local Java TCP port over D-Pipe and publishes an 8-character room code.
func (im *IrohManager) StartHost(localPort int, serverName string) (models.IrohState, error) {
	return im.StartHostWithOptions(IrohHostOptions{
		WantJava:   true,
		JavaPort:   localPort,
		ServerName: serverName,
	})
}

// StartHostWithOptions exposes Java TCP and/or Bedrock UDP over a single D-Pipe ticket.
func (im *IrohManager) StartHostWithOptions(opts IrohHostOptions) (models.IrohState, error) {
	return im.startHostWithBus(opts, nil)
}

func (im *IrohManager) startHostWithBus(opts IrohHostOptions, bus p2pSignalBus) (models.IrohState, error) {
	_ = im.Stop()

	opts = normalizeIrohHostOptions(opts)
	args, err := buildDPipeHostArgs(opts)
	if err != nil {
		return im.Status(), err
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
	im.state.WantJava = opts.WantJava
	im.state.WantBedrock = opts.WantBedrock
	im.state.LocalPort = opts.JavaPort
	if opts.WantJava {
		im.state.LocalAddr = fmt.Sprintf("127.0.0.1:%d", opts.JavaPort)
	} else {
		im.state.LocalAddr = ""
	}
	im.state.LocalBedrockPort = opts.BedrockPort
	if opts.WantBedrock {
		im.state.LocalBedrockAddr = fmt.Sprintf("127.0.0.1:%d", opts.BedrockPort)
	} else {
		im.state.LocalBedrockAddr = ""
	}
	im.state.ConnectionMode = "idle"
	im.state.Peers = 0
	im.state.RttMs = nil
	im.state.Reconnecting = false
	im.state.ReconnectReason = ""
	im.state.LastError = ""
	im.state.Logs = nil
	im.mu.Unlock()

	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = buildDPipeEnv()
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
			im.state.ConnectionMode = ""
			im.state.LastError = err.Error()
		}
		st := im.snapshotLocked()
		im.mu.Unlock()
		return st, fmt.Errorf("D-Pipe baslatilamadi: %w", err)
	}

	doneCh := make(chan struct{})
	im.mu.Lock()
	if im.stopSeq != seq {
		im.mu.Unlock()
		terminateSidecarProcess(cmd.Process)
		_ = cmd.Wait()
		close(doneCh)
		return im.Status(), errors.New("Iroh host iptal edildi")
	}
	im.cmd = cmd
	im.doneCh = doneCh
	im.mu.Unlock()

	ticketCh := make(chan string, 1)
	var ticketOnce sync.Once
	var stderrBuf []string
	var ioWG sync.WaitGroup
	ioWG.Add(2)

	scanStdout := func(r io.Reader) {
		defer ioWG.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			var foundTicket string
			im.mu.Lock()
			if im.stopSeq == seq {
				_, tok, handled := applyDPipeEvent(&im.state, line)
				if !handled {
					im.appendLogLocked(line)
				}
				foundTicket = tok
			}
			im.mu.Unlock()
			if foundTicket != "" {
				ticketOnce.Do(func() {
					ticketCh <- foundTicket
				})
			}
		}
	}

	scanStderr := func(r io.Reader) {
		defer ioWG.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			clean := strings.TrimSpace(line)
			im.mu.Lock()
			if im.stopSeq == seq {
				im.appendLogLocked(line)
				if clean != "" {
					stderrBuf = append(stderrBuf, clean)
					if len(stderrBuf) > 40 {
						stderrBuf = stderrBuf[len(stderrBuf)-40:]
					}
				}
			}
			im.mu.Unlock()
			if tok := extractDumbpipeTicket(line); tok != "" {
				ticketOnce.Do(func() {
					ticketCh <- tok
				})
			}
		}
	}

	go scanStdout(stdout)
	go scanStderr(stderr)

	exitCh := make(chan error, 1)
	go func() {
		ioWG.Wait()
		waitErr := cmd.Wait()
		im.mu.Lock()
		if im.stopSeq == seq {
			im.state.Running = false
			im.state.Mode = ""
			im.state.ConnectionMode = ""
			im.state.Peers = 0
			im.state.RttMs = nil
			im.state.Reconnecting = false
			im.state.ReconnectReason = ""
			if waitErr != nil && ctx.Err() == nil && im.state.LastError == "" {
				if detail := summarizeDPipeStderr(stderrBuf, im.state.Logs); detail != "" {
					im.state.LastError = fmt.Sprintf("D-Pipe kapandi (%v): %s", waitErr, detail)
				} else {
					im.state.LastError = fmt.Sprintf("D-Pipe kapandi: %v", waitErr)
				}
			}
		}
		im.mu.Unlock()
		close(doneCh)
		exitCh <- waitErr
	}()

	var ticket string
	select {
	case ticket = <-ticketCh:
	case wErr := <-exitCh:
		stBeforeStop := im.Status()
		_ = im.Stop()
		if stBeforeStop.LastError != "" {
			return im.Status(), errors.New(stBeforeStop.LastError)
		}
		if wErr == nil {
			wErr = errors.New("D-Pipe cikis yapti")
		}
		return im.Status(), fmt.Errorf("D-Pipe bilet uretemedi: %w", wErr)
	case <-time.After(14 * time.Second):
		_ = im.Stop()
		return im.Status(), errors.New("D-Pipe baglanti bileti zaman asimina ugradi")
	}

	if bus == nil {
		bus = newDefaultSignalBus()
	}
	topicHash, aesKey := deriveIrohSignaling(roomCode)
	go serveIrohSignalingLoop(ctx, bus, topicHash, aesKey, irohOfferInfo{
		Ticket:      ticket,
		ServerName:  opts.ServerName,
		WantJava:    opts.WantJava,
		WantBedrock: opts.WantBedrock,
		JavaPort:    opts.JavaPort,
		BedrockPort: opts.BedrockPort,
	})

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

func pickFreeLocalUDPPort(preferred int) (int, error) {
	if preferred <= 0 {
		preferred = 19132
	}
	uc, err := listenLocalUDPWithFallback(preferred)
	if err != nil {
		return 0, err
	}
	port := uc.LocalAddr().(*net.UDPAddr).Port
	_ = uc.Close()
	return port, nil
}

// StartJoin connects to an Iroh/D-Pipe host using an 8-character room code or raw ticket.
func (im *IrohManager) StartJoin(ticketOrCode string, preferredPort int) (models.IrohState, error) {
	return im.StartJoinWithOptions(IrohJoinOptions{
		TicketOrCode:         ticketOrCode,
		PreferredJavaPort:    preferredPort,
		PreferredBedrockPort: 19132,
	})
}

// StartJoinWithOptions connects to a dual-protocol D-Pipe host with optional Java/Bedrock overrides.
func (im *IrohManager) StartJoinWithOptions(opts IrohJoinOptions) (models.IrohState, error) {
	return im.startJoinWithBus(opts, nil, false)
}

func (im *IrohManager) startJoinWithBus(opts IrohJoinOptions, bus p2pSignalBus, disableLAN bool) (models.IrohState, error) {
	_ = im.Stop()

	rawInput := strings.TrimSpace(opts.TicketOrCode)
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
	im.state.ConnectionMode = "connecting"
	im.state.Peers = 0
	im.state.RttMs = nil
	im.state.Reconnecting = false
	im.state.ReconnectReason = ""
	im.state.LastError = ""
	im.state.Logs = nil
	im.mu.Unlock()

	ticket := rawInput
	roomCode := ""
	serverName := "SekaiLab MC"
	wantJava := true
	wantBedrock := false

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
		offer, err := exchangeIrohOfferViaBus(ctx, bus, roomCode)
		if err != nil {
			_ = im.Stop()
			im.mu.Lock()
			im.state.LastError = err.Error()
			st := im.snapshotLocked()
			im.mu.Unlock()
			return st, err
		}
		ticket = offer.Ticket
		serverName = offer.ServerName
		wantJava = offer.WantJava
		wantBedrock = offer.WantBedrock
	} else if opts.WantJava != nil || opts.WantBedrock != nil {
		if opts.WantJava != nil {
			wantJava = *opts.WantJava
		} else {
			wantJava = false
		}
		if opts.WantBedrock != nil {
			wantBedrock = *opts.WantBedrock
		} else {
			wantBedrock = false
		}
	} else {
		// Raw ticket pasted directly without explicit flags: enable both Java TCP and Bedrock UDP listeners locally
		wantJava = true
		wantBedrock = true
	}

	if opts.WantJava != nil {
		wantJava = *opts.WantJava
	}
	if opts.WantBedrock != nil {
		wantBedrock = *opts.WantBedrock
	}
	if !wantJava && !wantBedrock {
		wantJava = true
	}

	var localTCPPort, localUDPPort int
	var localTCPAddr, localUDPAddr string
	if wantJava {
		prefJava := opts.PreferredJavaPort
		if prefJava <= 0 {
			prefJava = 25565
		}
		p, err := pickFreeLocalTCPPort(prefJava)
		if err != nil {
			_ = im.Stop()
			return im.Status(), fmt.Errorf("yerel Java TCP portu acilamadi: %w", err)
		}
		localTCPPort = p
		localTCPAddr = fmt.Sprintf("127.0.0.1:%d", p)
	}
	if wantBedrock {
		prefBedrock := opts.PreferredBedrockPort
		if prefBedrock <= 0 {
			prefBedrock = 19132
		}
		p, err := pickFreeLocalUDPPort(prefBedrock)
		if err != nil {
			_ = im.Stop()
			return im.Status(), fmt.Errorf("yerel Bedrock UDP portu acilamadi: %w", err)
		}
		localUDPPort = p
		localUDPAddr = fmt.Sprintf("127.0.0.1:%d", p)
	}

	args, err := buildDPipeJoinArgs(ticket, localTCPPort, localUDPPort, wantJava, wantBedrock)
	if err != nil {
		_ = im.Stop()
		return im.Status(), err
	}

	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = buildDPipeEnv()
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
		return st, fmt.Errorf("D-Pipe istemcisi baslatilamadi: %w", err)
	}

	doneCh := make(chan struct{})
	im.mu.Lock()
	if im.stopSeq != seq {
		im.mu.Unlock()
		terminateSidecarProcess(cmd.Process)
		_ = cmd.Wait()
		close(doneCh)
		return im.Status(), errors.New("Iroh baglantisi iptal edildi")
	}
	im.cmd = cmd
	im.doneCh = doneCh
	im.state.Ticket = ticket
	im.state.RoomCode = roomCode
	im.state.WantJava = wantJava
	im.state.WantBedrock = wantBedrock
	im.state.LocalPort = localTCPPort
	im.state.LocalAddr = localTCPAddr
	im.state.LocalBedrockPort = localUDPPort
	im.state.LocalBedrockAddr = localUDPAddr
	im.mu.Unlock()

	var stderrBuf []string
	var ioWG sync.WaitGroup
	ioWG.Add(2)

	scanStdout := func(r io.Reader) {
		defer ioWG.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			im.mu.Lock()
			if im.stopSeq == seq {
				_, _, handled := applyDPipeEvent(&im.state, line)
				if !handled {
					im.appendLogLocked(line)
				}
			}
			im.mu.Unlock()
		}
	}

	scanStderr := func(r io.Reader) {
		defer ioWG.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			clean := strings.TrimSpace(line)
			im.mu.Lock()
			if im.stopSeq == seq {
				im.appendLogLocked(line)
				if clean != "" {
					stderrBuf = append(stderrBuf, clean)
					if len(stderrBuf) > 40 {
						stderrBuf = stderrBuf[len(stderrBuf)-40:]
					}
				}
			}
			im.mu.Unlock()
		}
	}

	go scanStdout(stdout)
	go scanStderr(stderr)

	go func() {
		ioWG.Wait()
		waitErr := cmd.Wait()
		im.mu.Lock()
		if im.stopSeq == seq {
			im.state.Running = false
			im.state.Mode = ""
			im.state.ConnectionMode = ""
			im.state.Peers = 0
			im.state.RttMs = nil
			im.state.Reconnecting = false
			im.state.ReconnectReason = ""
			if waitErr != nil && ctx.Err() == nil && im.state.LastError == "" {
				if detail := summarizeDPipeStderr(stderrBuf, im.state.Logs); detail != "" {
					im.state.LastError = fmt.Sprintf("D-Pipe baglantisi koptu (%v): %s", waitErr, detail)
				} else {
					im.state.LastError = fmt.Sprintf("D-Pipe baglantisi koptu: %v", waitErr)
				}
			}
		}
		im.mu.Unlock()
		close(doneCh)
	}()

	if !disableLAN && wantJava && localTCPPort > 0 {
		go engine.RunJavaLANBroadcaster(ctx, "SekaiLab Iroh - "+serverName, localTCPPort, nil, "")
	}

	return im.Status(), nil
}

// Stop terminates any active D-Pipe subprocess cleanly and resets active session state.
func (im *IrohManager) Stop() error {
	im.mu.Lock()
	im.stopSeq++
	cancel := im.cancel
	cmd := im.cmd
	doneCh := im.doneCh
	im.cancel = nil
	im.cmd = nil
	im.doneCh = nil
	im.state.Running = false
	im.state.Mode = ""
	im.state.Ticket = ""
	im.state.RoomCode = ""
	im.state.WantJava = false
	im.state.WantBedrock = false
	im.state.LocalPort = 0
	im.state.LocalAddr = ""
	im.state.LocalBedrockPort = 0
	im.state.LocalBedrockAddr = ""
	im.state.ConnectionMode = ""
	im.state.Peers = 0
	im.state.RttMs = nil
	im.state.Reconnecting = false
	im.state.ReconnectReason = ""
	im.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		signalSidecarGraceful(cmd.Process)
		if doneCh != nil {
			select {
			case <-doneCh:
				if cancel != nil {
					cancel()
				}
				return nil
			case <-time.After(250 * time.Millisecond):
			}
		}
		if cancel != nil {
			cancel()
		}
		terminateSidecarProcess(cmd.Process)
		if doneCh != nil {
			select {
			case <-doneCh:
			case <-time.After(2 * time.Second):
			}
		}
		return nil
	}
	if cancel != nil {
		cancel()
	}
	return nil
}
