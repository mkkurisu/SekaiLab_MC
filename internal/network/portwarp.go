package network

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

const (
	portwarpVersionsURL  = "https://client-api.portwarp.com/api/versions"
	portwarpDownloadBase = "https://portwarp.com/download"
	portwarpDashboardURL = "https://portwarp.com/dashboard"
	portwarpDeviceURL    = "https://portwarp.com/device"
)

var (
	portwarpDeviceURLRe  = regexp.MustCompile(`https://portwarp\.com/device[^\s"'<>]*`)
	portwarpDeviceCodeRe = regexp.MustCompile(`(?:^|\s)([A-Z0-9]{4}-[A-Z0-9]{4})(?:\s|$)`)
	portwarpEmailRe      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	portwarpHostRe       = regexp.MustCompile(`([a-zA-Z0-9.\-]+\.(?:pwrp\.cc|portwarp\.gg|portwarp\.com)(?::\d+)?)`)
	portwarpIDRe         = regexp.MustCompile(`^[a-fA-F0-9]{6,16}$`)
	portwarpPortRe       = regexp.MustCompile(`\b(?:127\.0\.0\.1|localhost|0\.0\.0\.0):(\d{2,5})\b`)
)

type PortwarpManager struct {
	dataDir string
	binDir  string

	mu          sync.Mutex
	binPath     string
	cmd         *exec.Cmd
	loginCmd    *exec.Cmd
	loginCancel context.CancelFunc
	state       models.PortwarpState
}

func NewPortwarpManager(dataDir, binDir string) *PortwarpManager {
	pm := &PortwarpManager{
		dataDir: dataDir,
		binDir:  binDir,
		state: models.PortwarpState{
			DashboardURL: portwarpDashboardURL,
		},
	}
	pm.refreshBinaryPathLocked()
	return pm
}

func (pm *PortwarpManager) refreshBinaryPathLocked() {
	if pm.state.DashboardURL == "" {
		pm.state.DashboardURL = portwarpDashboardURL
	}

	if runtime.GOOS != "windows" {
		nativeDir := strings.TrimSpace(os.Getenv("SEKAILAB_NATIVE_LIB_DIR"))
		if nativeDir == "" {
			nativeDir = strings.TrimSpace(os.Getenv("SEKAILINK_NATIVE_LIB_DIR"))
		}
		if nativeDir != "" {
			nativeCand := filepath.Join(nativeDir, "libpwrp_cli.so")
			if st, err := os.Stat(nativeCand); err == nil && !st.IsDir() {
				pm.binPath = nativeCand
				pm.state.BinaryPath = nativeCand
				pm.state.Installed = true
				return
			}
		}
	}

	binName := "pwrp"
	if runtime.GOOS == "windows" {
		binName = "pwrp.exe"
	}
	localBin := filepath.Join(pm.binDir, binName)
	if st, err := os.Stat(localBin); err == nil && !st.IsDir() {
		pm.binPath = localBin
		pm.state.BinaryPath = localBin
		pm.state.Installed = true
		return
	}
	if found, err := exec.LookPath(binName); err == nil {
		pm.binPath = found
		pm.state.BinaryPath = found
		pm.state.Installed = true
		return
	}

	pm.binPath = localBin
	pm.state.BinaryPath = localBin
	pm.state.Installed = false
}

func (pm *PortwarpManager) Status() models.PortwarpState {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if !pm.state.Installed {
		pm.refreshBinaryPathLocked()
	}
	return pm.snapshotLocked()
}

func (pm *PortwarpManager) snapshotLocked() models.PortwarpState {
	cp := pm.state
	cp.Addresses = append([]string{}, pm.state.Addresses...)
	cp.Tunnels = append([]models.PortwarpTunnelInfo{}, pm.state.Tunnels...)
	cp.Logs = append([]string{}, pm.state.Logs...)
	return cp
}

func matchPortwarpArchive(version, goos, goarch string) (archiveName, innerBin string, isZip bool) {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if v == "" {
		return "", "", false
	}
	switch goos {
	case "windows":
		switch goarch {
		case "amd64", "arm64":
			return fmt.Sprintf("pwrp-%s-windows-%s.zip", v, goarch), "pwrp.exe", true
		}
	case "linux", "android":
		switch goarch {
		case "amd64", "arm64":
			return fmt.Sprintf("pwrp-%s-linux-%s.tar.gz", v, goarch), "pwrp", false
		case "arm":
			return fmt.Sprintf("pwrp-%s-linux-armv7.tar.gz", v), "pwrp", false
		}
	case "darwin":
		switch goarch {
		case "amd64", "arm64":
			return fmt.Sprintf("pwrp-%s-darwin-%s.tar.gz", v, goarch), "pwrp", false
		}
	}
	return "", "", false
}

// Install downloads, SHA-256 verifies, and extracts the PortWarp CLI binary for this platform.
func (pm *PortwarpManager) Install(ctx context.Context) (models.PortwarpState, error) {
	pm.mu.Lock()
	pm.refreshBinaryPathLocked()
	if pm.state.Installed {
		pm.mu.Unlock()
		return pm.RefreshAuth(ctx), nil
	}
	destPath := pm.binPath
	pm.mu.Unlock()

	if err := os.MkdirAll(pm.binDir, 0o755); err != nil {
		return pm.Status(), err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, portwarpVersionsURL, nil)
	if err != nil {
		return pm.Status(), err
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return pm.Status(), fmt.Errorf("PortWarp surum bilgisi alinamadi: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return pm.Status(), fmt.Errorf("PortWarp version API HTTP %d", resp.StatusCode)
	}

	var vers struct {
		CLI struct {
			Version string `json:"version"`
		} `json:"cli"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&vers); err != nil {
		return pm.Status(), fmt.Errorf("PortWarp surum JSON hatasi: %w", err)
	}
	archiveName, innerBin, isZip := matchPortwarpArchive(vers.CLI.Version, runtime.GOOS, runtime.GOARCH)
	if archiveName == "" {
		return pm.Status(), fmt.Errorf("bu isletim sistemi/mimari icin PortWarp desteklenmiyor (%s/%s)", runtime.GOOS, runtime.GOARCH)
	}

	tmpArchive := filepath.Join(pm.binDir, archiveName+".download")
	defer os.Remove(tmpArchive)

	dlURL := portwarpDownloadBase + "/" + archiveName
	if err := downloadFileHTTP(ctx, dlURL, tmpArchive, 4*time.Minute); err != nil {
		return pm.Status(), fmt.Errorf("PortWarp CLI indirilemedi: %w", err)
	}

	if checksumTxt, err := fetchSmallTextHTTP(ctx, portwarpDownloadBase+"/checksums.txt"); err == nil && checksumTxt != "" {
		if err := verifySHA256FromChecksums(tmpArchive, archiveName, checksumTxt); err != nil {
			return pm.Status(), err
		}
	}

	if err := extractPortwarpBinary(tmpArchive, destPath, innerBin, isZip); err != nil {
		return pm.Status(), fmt.Errorf("PortWarp arsivi acilamadi: %w", err)
	}

	pm.mu.Lock()
	pm.refreshBinaryPathLocked()
	pm.state.Version = strings.TrimSpace(vers.CLI.Version)
	pm.state.LastError = ""
	pm.mu.Unlock()

	return pm.RefreshAuth(ctx), nil
}

func downloadFileHTTP(ctx context.Context, urlStr, destPath string, timeout time.Duration) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		_ = os.Remove(destPath)
		return err
	}
	return out.Close()
}

func fetchSmallTextHTTP(ctx context.Context, urlStr string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	resp, err := (&http.Client{Timeout: 12 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func verifySHA256FromChecksums(filePath, archiveName, checksumText string) error {
	var expected string
	for _, line := range strings.Split(checksumText, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == archiveName {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if expected == "" {
		return nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("PortWarp SHA-256 dogrulama hatasi (beklenen %s, alinan %s)", expected, actual)
	}
	return nil
}

func extractPortwarpBinary(archivePath, destPath, innerBin string, isZip bool) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	tmpPart := destPath + ".part"
	_ = os.Remove(tmpPart)

	writeStream := func(r io.Reader) error {
		out, err := os.Create(tmpPart)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, r); err != nil {
			_ = out.Close()
			_ = os.Remove(tmpPart)
			return err
		}
		if err := out.Close(); err != nil {
			_ = os.Remove(tmpPart)
			return err
		}
		_ = os.Chmod(tmpPart, 0o755)
		if runtime.GOOS == "windows" {
			_ = os.Remove(destPath)
		}
		return os.Rename(tmpPart, destPath)
	}

	if isZip {
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return err
		}
		defer zr.Close()

		for _, f := range zr.File {
			if f.FileInfo().IsDir() || strings.Contains(f.Name, "..") {
				continue
			}
			if strings.EqualFold(filepath.Base(f.Name), innerBin) {
				rc, err := f.Open()
				if err != nil {
					return err
				}
				wErr := writeStream(rc)
				_ = rc.Close()
				return wErr
			}
		}
		return fmt.Errorf("zip arsivinde %s bulunamadi", innerBin)
	}

	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg || strings.Contains(hdr.Name, "..") {
			continue
		}
		if strings.EqualFold(filepath.Base(hdr.Name), innerBin) {
			return writeStream(tr)
		}
	}
	return fmt.Errorf("tar.gz arsivinde %s bulunamadi", innerBin)
}

func runPortwarpCmd(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	configurePlayitWindow(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "TERM=dumb")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func cleanPortwarpText(raw string) string {
	return ansiEscapeRe.ReplaceAllString(strings.ReplaceAll(raw, "\r", ""), "")
}

func parsePortwarpStatusOutput(raw string) (loggedIn bool, account string) {
	clean := cleanPortwarpText(raw)
	lower := strings.ToLower(clean)
	if strings.TrimSpace(clean) == "" ||
		strings.Contains(lower, "not logged in") ||
		strings.Contains(lower, "not authenticated") ||
		strings.Contains(lower, "run 'pwrp login'") ||
		strings.Contains(lower, "run: pwrp login") {
		return false, ""
	}
	if m := portwarpEmailRe.FindString(clean); m != "" {
		return true, m
	}
	for _, line := range strings.Split(clean, "\n") {
		trimmed := strings.TrimSpace(line)
		low := strings.ToLower(trimmed)
		for _, prefix := range []string{"logged in as", "account:", "user:", "email:"} {
			if idx := strings.Index(low, prefix); idx >= 0 {
				rest := strings.TrimSpace(trimmed[idx+len(prefix):])
				rest = strings.Trim(rest, ": ")
				if rest != "" {
					return true, rest
				}
			}
		}
	}
	if strings.Contains(lower, "logged in") || strings.Contains(lower, "authenticated") || strings.Contains(lower, "workspace") {
		return true, ""
	}
	return false, ""
}

func isPortwarpTunnelHost(candidate string) bool {
	low := strings.ToLower(strings.TrimSpace(candidate))
	if low == "" {
		return false
	}
	if strings.HasPrefix(low, "client-api.portwarp.com") ||
		strings.HasPrefix(low, "api.portwarp.com") ||
		low == "portwarp.com" ||
		strings.HasPrefix(low, "portwarp.com:") ||
		low == "www.portwarp.com" {
		return false
	}
	return true
}

func normalizePortwarpProto(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	switch {
	case strings.Contains(low, "udp") && strings.Contains(low, "tcp"):
		return "tcp+udp"
	case strings.Contains(low, "udp"):
		return "udp"
	case strings.Contains(low, "tcp"):
		return "tcp"
	case strings.Contains(low, "http"):
		return "http"
	default:
		return ""
	}
}

func parsePortwarpTunnelsOutput(tunnelsOut, psOut string) (tunnels []models.PortwarpTunnelInfo, addrs []string, javaAddr, bedrockAddr string, running bool) {
	seenAddr := make(map[string]bool)
	byKey := make(map[string]int)

	addAddr := func(addr, proto string) {
		if !isPortwarpTunnelHost(addr) {
			return
		}
		if !seenAddr[addr] {
			seenAddr[addr] = true
			addrs = append(addrs, addr)
		}
		if proto == "udp" || proto == "bedrock" {
			if bedrockAddr == "" {
				bedrockAddr = addr
			}
			return
		}
		if proto == "tcp+udp" {
			if javaAddr == "" {
				javaAddr = addr
			}
			if bedrockAddr == "" {
				bedrockAddr = addr
			}
			return
		}
		if proto != "http" && javaAddr == "" {
			javaAddr = addr
		}
	}

	parseLines := func(raw string, isPS bool) {
		clean := cleanPortwarpText(raw)
		for _, line := range strings.Split(clean, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			firstTok := strings.Fields(trimmed)[0]
			if strings.HasPrefix(trimmed, "â”€") || strings.HasPrefix(trimmed, "-") || (strings.HasPrefix(trimmed, "â”‚") && !strings.Contains(trimmed, ".")) {
				// allow table data rows that contain dots or IDs
				if !portwarpHostRe.MatchString(trimmed) && !portwarpIDRe.MatchString(firstTok) {
					continue
				}
			}
			low := strings.ToLower(trimmed)
			if strings.Contains(low, "no background daemon") ||
				strings.Contains(low, "no running sessions") ||
				strings.Contains(low, "no tunnels") ||
				strings.Contains(low, "not logged in") {
				continue
			}

			rowRunning := isPS && (strings.Contains(low, "online") || strings.Contains(low, "connected") || strings.Contains(low, "running") || strings.Contains(low, "active"))
			if !rowRunning && (strings.Contains(low, "online") || strings.Contains(low, "connected") || strings.Contains(low, "running")) {
				rowRunning = true
			}
			if rowRunning {
				running = true
			}

			var pubAddr string
			for _, m := range portwarpHostRe.FindAllString(trimmed, -1) {
				if isPortwarpTunnelHost(m) {
					pubAddr = m
					break
				}
			}
			if pubAddr == "" && !rowRunning {
				continue
			}

			var proto string
			if strings.Contains(low, "bedrock") || (strings.Contains(low, "udp") && !strings.Contains(low, "tcp")) {
				proto = "udp"
			} else if strings.Contains(low, "tcp+udp") || (strings.Contains(low, "tcp") && strings.Contains(low, "udp")) {
				proto = "tcp+udp"
			} else if strings.Contains(low, "tcp") || strings.Contains(low, "java") {
				proto = "tcp"
			} else if strings.Contains(low, "http") {
				proto = "http"
			}

			localPort := 0
			if pm := portwarpPortRe.FindStringSubmatch(trimmed); len(pm) >= 2 {
				localPort, _ = strconv.Atoi(pm[1])
				if proto == "" {
					if localPort == 19132 || localPort == 19133 {
						proto = "udp"
					} else if localPort == 25565 {
						proto = "tcp"
					}
				}
			}

			if pubAddr != "" {
				addAddr(pubAddr, proto)
			}

			var id string
			fields := strings.Fields(strings.NewReplacer("â”‚", " ", "|", " ").Replace(trimmed))
			for _, fld := range fields {
				if portwarpIDRe.MatchString(fld) {
					id = fld
					break
				}
			}

			status := "configured"
			if rowRunning {
				status = "running"
			}

			key := id
			if key == "" {
				key = pubAddr
			}
			if key == "" {
				continue
			}
			info := models.PortwarpTunnelInfo{
				ID:         id,
				Protocol:   proto,
				PublicAddr: pubAddr,
				LocalPort:  localPort,
				Status:     status,
			}
			if idx, ok := byKey[key]; ok {
				if info.Protocol != "" {
					tunnels[idx].Protocol = info.Protocol
				}
				if info.PublicAddr != "" {
					tunnels[idx].PublicAddr = info.PublicAddr
				}
				if info.LocalPort > 0 {
					tunnels[idx].LocalPort = info.LocalPort
				}
				if rowRunning {
					tunnels[idx].Status = "running"
				}
			} else {
				byKey[key] = len(tunnels)
				tunnels = append(tunnels, info)
			}
		}
	}

	parseLines(tunnelsOut, false)
	parseLines(psOut, true)
	return tunnels, addrs, javaAddr, bedrockAddr, running
}

// RefreshAuth queries `pwrp status`, `pwrp tunnels`, and `pwrp ps --once` to sync account & tunnel state.
func (pm *PortwarpManager) RefreshAuth(ctx context.Context) models.PortwarpState {
	pm.mu.Lock()
	pm.refreshBinaryPathLocked()
	bin := pm.binPath
	installed := pm.state.Installed
	pm.mu.Unlock()

	if !installed || bin == "" {
		return pm.Status()
	}

	verCtx, cancelVer := context.WithTimeout(ctx, 3*time.Second)
	verRaw, _ := runPortwarpCmd(verCtx, bin, "version")
	cancelVer()
	verClean := strings.TrimSpace(cleanPortwarpText(verRaw))

	stCtx, cancelSt := context.WithTimeout(ctx, 5*time.Second)
	stRaw, stErr := runPortwarpCmd(stCtx, bin, "status")
	cancelSt()

	loggedIn, account := parsePortwarpStatusOutput(stRaw)
	if !loggedIn && stErr == nil && account != "" {
		loggedIn = true
	}

	var (
		tunnels     []models.PortwarpTunnelInfo
		addrs       []string
		javaAddr    string
		bedrockAddr string
		psRunning   bool
	)
	if loggedIn {
		tCtx, cancelT := context.WithTimeout(ctx, 5*time.Second)
		tRaw, _ := runPortwarpCmd(tCtx, bin, "tunnels")
		cancelT()

		pCtx, cancelP := context.WithTimeout(ctx, 5*time.Second)
		pRaw, _ := runPortwarpCmd(pCtx, bin, "ps", "--once")
		cancelP()

		tunnels, addrs, javaAddr, bedrockAddr, psRunning = parsePortwarpTunnelsOutput(tRaw, pRaw)
	}

	pm.mu.Lock()
	if verClean != "" {
		for _, line := range strings.Split(verClean, "\n") {
			if strings.Contains(strings.ToLower(line), "pwrp") || strings.HasPrefix(strings.TrimSpace(line), "v") {
				pm.state.Version = strings.TrimSpace(line)
				break
			}
		}
	}
	pm.state.LoggedIn = loggedIn
	if loggedIn {
		pm.state.Account = account
		pm.state.LoggingIn = false
		pm.state.LoginURL = ""
		pm.state.LoginCode = ""
		if len(tunnels) > 0 {
			pm.state.Tunnels = tunnels
		} else {
			pm.state.Tunnels = nil
		}
		if len(addrs) > 0 {
			pm.state.Addresses = addrs
		}
		if javaAddr != "" {
			pm.state.JavaAddress = javaAddr
		}
		if bedrockAddr != "" {
			pm.state.BedrockAddress = bedrockAddr
		}
		if psRunning || pm.cmd != nil {
			pm.state.Running = true
		} else {
			pm.state.Running = false
		}
	} else {
		pm.state.Account = ""
		pm.state.Tunnels = nil
		if pm.cmd == nil {
			pm.state.Running = false
		}
	}
	st := pm.snapshotLocked()
	pm.mu.Unlock()
	return st
}

// StartLogin installs pwrp if needed and launches `pwrp login` to capture the device verification URL & code.
func (pm *PortwarpManager) StartLogin(ctx context.Context) (models.PortwarpState, error) {
	pm.mu.Lock()
	pm.refreshBinaryPathLocked()
	installed := pm.state.Installed
	pm.mu.Unlock()

	if !installed {
		if _, err := pm.Install(ctx); err != nil {
			return pm.Status(), err
		}
	}

	stNow := pm.RefreshAuth(ctx)
	if stNow.LoggedIn {
		return stNow, nil
	}

	pm.mu.Lock()
	if pm.loginCancel != nil {
		pm.loginCancel()
		pm.loginCancel = nil
	}
	if pm.loginCmd != nil && pm.loginCmd.Process != nil {
		_ = pm.loginCmd.Process.Kill()
		pm.loginCmd = nil
	}

	bin := pm.binPath
	loginCtx, cancelLogin := context.WithTimeout(context.Background(), 5*time.Minute)
	cmd := exec.CommandContext(loginCtx, bin, "login")
	configurePlayitWindow(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "TERM=dumb")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancelLogin()
		pm.mu.Unlock()
		return pm.Status(), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancelLogin()
		pm.mu.Unlock()
		return pm.Status(), err
	}
	if err := cmd.Start(); err != nil {
		cancelLogin()
		pm.state.LastError = err.Error()
		pm.mu.Unlock()
		return pm.Status(), err
	}

	pm.loginCmd = cmd
	pm.loginCancel = cancelLogin
	pm.state.LoggingIn = true
	pm.state.LoginURL = portwarpDeviceURL
	pm.state.LoginCode = ""
	pm.state.LastError = ""
	pm.mu.Unlock()

	readyCh := make(chan struct{}, 1)
	signalReady := func() {
		select {
		case readyCh <- struct{}{}:
		default:
		}
	}

	var wg sync.WaitGroup
	readPipe := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := sc.Text()
			pm.mu.Lock()
			pm.parsePortwarpLineLocked(line, true)
			hasCode := pm.state.LoginCode != ""
			pm.mu.Unlock()
			if hasCode {
				signalReady()
			}
		}
	}
	wg.Add(2)
	go readPipe(stdout)
	go readPipe(stderr)

	go func() {
		wg.Wait()
		waitErr := cmd.Wait()
		signalReady()

		pm.mu.Lock()
		wasCurrent := pm.loginCmd == cmd
		if wasCurrent {
			pm.loginCmd = nil
			if pm.loginCancel != nil {
				pm.loginCancel()
				pm.loginCancel = nil
			}
			pm.state.LoggingIn = false
			if waitErr == nil {
				pm.state.LoggedIn = true
				pm.state.LoginURL = ""
				pm.state.LoginCode = ""
				pm.state.LastError = ""
			} else if loginCtx.Err() == nil && pm.state.LastError == "" {
				pm.state.LastError = fmt.Sprintf("PortWarp giris tamamlanamadi: %v", waitErr)
			}
		}
		pm.mu.Unlock()

		if wasCurrent && waitErr == nil {
			_ = pm.RefreshAuth(context.Background())
		}
	}()

	select {
	case <-readyCh:
	case <-time.After(4 * time.Second):
	case <-ctx.Done():
	}
	return pm.Status(), nil
}

// Logout stops active PortWarp tunnels and signs out the local CLI session.
func (pm *PortwarpManager) Logout(ctx context.Context) (models.PortwarpState, error) {
	_ = pm.Stop()

	pm.mu.Lock()
	pm.refreshBinaryPathLocked()
	bin := pm.binPath
	installed := pm.state.Installed
	pm.mu.Unlock()

	if installed && bin != "" {
		outCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		_, _ = runPortwarpCmd(outCtx, bin, "logout")
		cancel()
	}

	pm.mu.Lock()
	pm.state.LoggedIn = false
	pm.state.LoggingIn = false
	pm.state.Account = ""
	pm.state.LoginURL = ""
	pm.state.LoginCode = ""
	pm.state.Running = false
	pm.state.JavaAddress = ""
	pm.state.BedrockAddress = ""
	pm.state.Addresses = nil
	pm.state.Tunnels = nil
	pm.state.LastError = ""
	st := pm.snapshotLocked()
	pm.mu.Unlock()
	return st, nil
}

// Start connects configured PortWarp tunnels to localhost and streams live tunnel logs/addresses.
func (pm *PortwarpManager) Start(selector string) (models.PortwarpState, error) {
	pm.mu.Lock()
	pm.refreshBinaryPathLocked()
	if !pm.state.Installed {
		pm.mu.Unlock()
		return pm.Status(), fmt.Errorf("PortWarp CLI kurulu degil. Once 'PortWarp Kur' butonuna tiklayin")
	}
	alreadyLogged := pm.state.LoggedIn
	pm.mu.Unlock()

	if !alreadyLogged {
		refreshed := pm.RefreshAuth(context.Background())
		if !refreshed.LoggedIn {
			return pm.Status(), fmt.Errorf("once PortWarp hesabina giris yapin (Giris Yap butonuna tiklayin)")
		}
	}

	pm.mu.Lock()
	if pm.cmd != nil && pm.cmd.Process != nil {
		_ = pm.cmd.Process.Kill()
		pm.cmd = nil
	}
	bin := pm.binPath
	args := []string{"connect", "--local-host", "127.0.0.1"}
	if sel := strings.TrimSpace(selector); sel != "" {
		args = append(args, sel)
	} else {
		args = append(args, "--all")
	}

	cmd := exec.Command(bin, args...)
	configurePlayitWindow(cmd)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "TERM=dumb")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		pm.mu.Unlock()
		return pm.Status(), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		pm.mu.Unlock()
		return pm.Status(), err
	}
	if err := cmd.Start(); err != nil {
		pm.state.LastError = err.Error()
		pm.mu.Unlock()
		return pm.Status(), err
	}

	pm.cmd = cmd
	pm.state.Running = true
	pm.state.LastError = ""
	pm.mu.Unlock()

	var wg sync.WaitGroup
	readPipe := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := sc.Text()
			pm.mu.Lock()
			pm.parsePortwarpLineLocked(line, false)
			pm.mu.Unlock()
		}
	}
	wg.Add(2)
	go readPipe(stdout)
	go readPipe(stderr)

	go func(startedCmd *exec.Cmd) {
		time.Sleep(2200 * time.Millisecond)
		pm.mu.Lock()
		stillSame := pm.cmd == startedCmd && pm.state.Running
		pm.mu.Unlock()
		if stillSame {
			_ = pm.RefreshAuth(context.Background())
		}
	}(cmd)

	go func(startedCmd *exec.Cmd) {
		wg.Wait()
		err := startedCmd.Wait()
		pm.mu.Lock()
		if pm.cmd == startedCmd {
			pm.cmd = nil
			pm.state.Running = false
			if err != nil && pm.state.LastError == "" {
				pm.state.LastError = err.Error()
			}
		}
		pm.mu.Unlock()
	}(cmd)

	return pm.Status(), nil
}

// Stop terminates any running PortWarp login/connect process and stops background pwrp daemon sessions.
func (pm *PortwarpManager) Stop() error {
	pm.mu.Lock()
	hadActive := pm.state.Running || pm.cmd != nil || pm.loginCmd != nil
	if !hadActive {
		for _, t := range pm.state.Tunnels {
			if strings.EqualFold(t.Status, "running") {
				hadActive = true
				break
			}
		}
	}
	if pm.loginCancel != nil {
		pm.loginCancel()
		pm.loginCancel = nil
	}
	if pm.loginCmd != nil && pm.loginCmd.Process != nil {
		_ = pm.loginCmd.Process.Kill()
		pm.loginCmd = nil
	}
	if pm.cmd != nil && pm.cmd.Process != nil {
		_ = pm.cmd.Process.Kill()
		pm.cmd = nil
	}
	bin := pm.binPath
	installed := pm.state.Installed
	pm.state.Running = false
	pm.state.LoggingIn = false
	pm.mu.Unlock()

	if installed && bin != "" && hadActive {
		ctx1, cancel1 := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = runPortwarpCmd(ctx1, bin, "stop", "--all")
		cancel1()

		ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = runPortwarpCmd(ctx2, bin, "daemon", "stop")
		cancel2()
	}
	return nil
}

func (pm *PortwarpManager) parsePortwarpLineLocked(rawLine string, isLogin bool) {
	line := strings.TrimSpace(cleanPortwarpText(rawLine))
	if line == "" {
		return
	}

	pm.state.Logs = append(pm.state.Logs, line)
	if len(pm.state.Logs) > 150 {
		pm.state.Logs = pm.state.Logs[len(pm.state.Logs)-150:]
	}

	if isLogin {
		if m := portwarpDeviceURLRe.FindString(line); m != "" {
			pm.state.LoginURL = m
		}
		if cm := portwarpDeviceCodeRe.FindStringSubmatch(line); len(cm) >= 2 {
			pm.state.LoginCode = cm[1]
		}
	}

	low := strings.ToLower(line)
	if strings.Contains(low, "not logged in") {
		pm.state.LoggedIn = false
		pm.state.LastError = "PortWarp hesabi bagli degil. Once 'Giris Yap' butonundan hesabinizi onaylayin."
	} else if strings.Contains(low, "no enabled tunnels") || strings.Contains(low, "no tunnels") || strings.Contains(low, "no configured tunnels") {
		pm.state.LastError = "PortWarp hesabinizda aktif tunel bulunamadi. Paneli Ac butonundan Minecraft TCP (25565) / UDP (19132) tuneli olusturun."
	}

	for _, addr := range portwarpHostRe.FindAllString(line, -1) {
		if !isPortwarpTunnelHost(addr) {
			continue
		}
		seen := false
		for _, ex := range pm.state.Addresses {
			if ex == addr {
				seen = true
				break
			}
		}
		if !seen {
			pm.state.Addresses = append(pm.state.Addresses, addr)
		}
		if strings.Contains(low, "udp") || strings.Contains(low, "19132") || strings.Contains(low, "bedrock") {
			if pm.state.BedrockAddress == "" {
				pm.state.BedrockAddress = addr
			}
		} else {
			if pm.state.JavaAddress == "" {
				pm.state.JavaAddress = addr
			}
		}
	}
}
