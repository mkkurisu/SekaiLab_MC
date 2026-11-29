package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
	"github.com/FutureGadgetLab/sekailab-mc/internal/storage"
)

const maxConsoleBuffer = 1000

var (
	ansiEscapeRe  = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	playerJoinRe  = regexp.MustCompile(`(?i):\s+([A-Za-z0-9_.\- ]{1,32})\s*(?:\[/[^\]]+\])?\s+logged in with entity id|Player connected:\s*([^,]+)`)
	playerLeaveRe = regexp.MustCompile(`(?i):\s+([A-Za-z0-9_.\- ]{1,32})\s+lost connection|Player disconnected:\s*([^,]+)`)
	serverReadyRe = regexp.MustCompile(`Done \([^)]+\)! For help, type "help"|Server started\.|Listening on /`)
	tpsLineRe     = regexp.MustCompile(`TPS from last 1m, 5m, 15m:\s*\*?([0-9]+(?:[.,][0-9]+)?)`)
)

type runningProc struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	startedAt time.Time
	stopCh    chan struct{}
	stopping  bool
	lanCancel context.CancelFunc
}

type consoleState struct {
	mu      sync.RWMutex
	lines   []models.ConsoleLine
	players map[string]models.PlayerInfo
	tps     float64
	subs    map[chan models.WSMessage]struct{}
}

func newConsoleState() *consoleState {
	return &consoleState{
		lines:   make([]models.ConsoleLine, 0, 256),
		players: make(map[string]models.PlayerInfo),
		tps:     20.0,
		subs:    make(map[chan models.WSMessage]struct{}),
	}
}

type cachedMaxPlayers struct {
	val       int
	expiresAt time.Time
}

type Manager struct {
	store *storage.Store

	mu              sync.Mutex
	procs           map[string]*runningProc
	consoles        map[string]*consoleState
	maxPlayersCache map[string]cachedMaxPlayers
	onPlayerJoin    func(inst models.ServerInstance, playerName string)
	shuttingDown    bool
}

// SetOnPlayerJoin registers a callback invoked asynchronously whenever a player logs into a running server.
func (m *Manager) SetOnPlayerJoin(fn func(inst models.ServerInstance, playerName string)) {
	m.mu.Lock()
	m.onPlayerJoin = fn
	m.mu.Unlock()
}

func NewManager(store *storage.Store) *Manager {
	return &Manager{
		store:           store,
		procs:           make(map[string]*runningProc),
		consoles:        make(map[string]*consoleState),
		maxPlayersCache: make(map[string]cachedMaxPlayers),
	}
}

// InvalidateMetricsCache clears any cached server.properties values for an instance.
func (m *Manager) InvalidateMetricsCache(id string) {
	m.mu.Lock()
	delete(m.maxPlayersCache, id)
	m.mu.Unlock()
}

func (m *Manager) getMaxPlayersCached(inst models.ServerInstance) int {
	now := time.Now()
	m.mu.Lock()
	if c, ok := m.maxPlayersCache[inst.ID]; ok && now.Before(c.expiresAt) {
		m.mu.Unlock()
		return c.val
	}
	m.mu.Unlock()

	props, _ := ReadProperties(inst.Path)
	maxPlayers, _ := strconv.Atoi(props["max-players"])
	if maxPlayers <= 0 {
		maxPlayers = 20
	}
	m.mu.Lock()
	m.maxPlayersCache[inst.ID] = cachedMaxPlayers{
		val:       maxPlayers,
		expiresAt: now.Add(15 * time.Second),
	}
	m.mu.Unlock()
	return maxPlayers
}

func (m *Manager) getConsole(id string) *consoleState {
	m.mu.Lock()
	defer m.mu.Unlock()
	cs, ok := m.consoles[id]
	if !ok {
		cs = newConsoleState()
		m.consoles[id] = cs
	}
	return cs
}

func (m *Manager) Subscribe(id string) (chan models.WSMessage, []models.ConsoleLine, func()) {
	cs := m.getConsole(id)
	ch := make(chan models.WSMessage, 128)
	cs.mu.Lock()
	cs.subs[ch] = struct{}{}
	history := make([]models.ConsoleLine, len(cs.lines))
	copy(history, cs.lines)
	cs.mu.Unlock()

	unsub := func() {
		cs.mu.Lock()
		delete(cs.subs, ch)
		cs.mu.Unlock()
	}
	return ch, history, unsub
}

func (m *Manager) broadcast(id string, msg models.WSMessage) {
	cs := m.getConsole(id)
	cs.mu.RLock()
	for ch := range cs.subs {
		select {
		case ch <- msg:
		default:
		}
	}
	cs.mu.RUnlock()
}

func (m *Manager) appendConsole(id, level, text string) {
	line := models.ConsoleLine{
		Timestamp: time.Now(),
		Level:     level,
		Text:      text,
	}
	cs := m.getConsole(id)
	cs.mu.Lock()
	if len(cs.lines) >= maxConsoleBuffer {
		copy(cs.lines, cs.lines[1:])
		cs.lines[len(cs.lines)-1] = line
	} else {
		cs.lines = append(cs.lines, line)
	}
	cs.mu.Unlock()
	m.broadcast(id, models.WSMessage{Type: "console", Data: line})
}

func (m *Manager) AppendConsoleWarning(id, text string) {
	m.appendConsole(id, "WARN", text)
}

func (m *Manager) CreateServer(req models.ServerInstance) (models.ServerInstance, error) {
	if strings.TrimSpace(req.Name) == "" {
		return req, fmt.Errorf("sunucu adi bos olamaz")
	}
	if req.ID == "" {
		buf := make([]byte, 4)
		_, _ = rand.Read(buf)
		req.ID = "srv-" + hex.EncodeToString(buf)
	}
	if req.JavaPort <= 0 {
		req.JavaPort = 25565
	}
	if req.BedrockPort <= 0 {
		req.BedrockPort = 19132
	}
	if req.CrossPlay.BedrockPort <= 0 {
		req.CrossPlay.BedrockPort = req.BedrockPort
	}
	if req.MemoryMB <= 0 {
		req.MemoryMB = 2048
	}
	if req.JVMPreset == "" {
		req.JVMPreset = models.JVMAikar
	}
	if req.ActiveWorld == "" {
		if req.Engine == models.EngineBDS {
			req.ActiveWorld = "Bedrock level"
		} else {
			req.ActiveWorld = "world"
		}
	}
	req.WorldSeed = strings.TrimSpace(req.WorldSeed)
	if req.AllowCustomSkins == nil {
		allow := true
		req.AllowCustomSkins = &allow
	}
	req.Path = filepath.Join(m.store.ServersDir(), req.ID)
	req.CreatedAt = time.Now()
	req.Status = models.StatusOffline

	if err := os.MkdirAll(req.Path, 0o755); err != nil {
		return req, err
	}
	if err := m.store.SaveInstance(req); err != nil {
		return req, err
	}
	return req, nil
}

func (m *Manager) ensureJavaForInstance(ctx context.Context, inst models.ServerInstance, progress func(string)) (JavaInfo, error) {
	cfg := m.store.GetConfig()
	javaInfo, reqMajor, sufficient := DetectJavaForInstance(inst.MCVersion, inst.JavaPath, cfg.JavaPath, m.store.DataDir())
	if javaInfo.Detected && sufficient {
		return javaInfo, nil
	}
	if DetectPlatformMode() == "android" {
		if !javaInfo.Detected {
			return JavaInfo{}, fmt.Errorf("%s", Tr("Android Java çalışma ortamı hazır değil — otomatik bağımlılık kurulumu gerekli", "Android Java runtime is not ready — automatic dependency setup required"))
		}
		if IsEnglish() {
			return JavaInfo{}, fmt.Errorf("Java %d+ required for Minecraft %s (found: Java %d). Please install the latest Java package", reqMajor, inst.MCVersion, javaInfo.Major)
		}
		return JavaInfo{}, fmt.Errorf("Minecraft %s için Java %d+ gerekli (bulunan: Java %d). En güncel Java paketini kurun", inst.MCVersion, reqMajor, javaInfo.Major)
	}
	if progress != nil {
		progress(Tr(fmt.Sprintf("En güncel uyumlu Java (%d+) otomatik indiriliyor...", reqMajor), fmt.Sprintf("Auto-downloading latest compatible Java (%d+)...", reqMajor)))
	}
	info, err := InstallManagedJREWithProgress(ctx, m.store.DataDir(), reqMajor, func(msg string, _ int) {
		if progress != nil {
			progress(msg)
		}
	})
	if err != nil {
		return JavaInfo{}, fmt.Errorf(Tr("Java %d+ otomatik kurulumu başarısız: %w", "Java %d+ automatic installation failed: %w"), reqMajor, err)
	}
	_, _ = m.store.UpdateConfig(func(c *models.AppConfig) {
		c.JavaPath = info.Path
	})
	return info, nil
}

func hasRunnableServerArtifact(inst models.ServerInstance) bool {
	if inst.Engine == models.EngineBDS {
		exeName := "bedrock_server"
		if runtime.GOOS == "windows" {
			exeName = "bedrock_server.exe"
		}
		_, err := os.Stat(filepath.Join(inst.Path, exeName))
		return err == nil
	}
	if inst.Engine == models.EngineNeoForge && findNeoForgeArgsFile(inst.Path) != "" {
		return true
	}
	_, err := os.Stat(filepath.Join(inst.Path, "server.jar"))
	return err == nil
}

func (m *Manager) InstallServer(ctx context.Context, id string) error {
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return err
	}
	if m.IsRunning(id) {
		return fmt.Errorf("calisan sunucu uzerinde kurulum yapilamaz, once durdurun")
	}

	inst.Status = models.StatusInstalling
	inst.LastError = ""
	_ = m.store.SaveInstance(inst)
	m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})

	progress := func(msg string) {
		m.appendConsole(id, "INFO", Tr("[Kurulum] ", "[Setup] ")+msg)
		m.broadcast(id, models.WSMessage{Type: "install_progress", Data: msg})
	}

	var javaInfo JavaInfo
	if inst.Engine != models.EngineBDS {
		var jErr error
		javaInfo, jErr = m.ensureJavaForInstance(ctx, inst, progress)
		if jErr != nil {
			inst.Status = models.StatusError
			inst.LastError = jErr.Error()
			_ = m.store.SaveInstance(inst)
			m.appendConsole(id, "ERROR", Tr("[Kurulum Hatası] ", "[Setup Error] ")+jErr.Error())
			m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
			return jErr
		}
	}

	if err := InstallEngineArtifacts(ctx, inst, javaInfo.Path, progress); err != nil {
		inst.Status = models.StatusError
		inst.LastError = err.Error()
		_ = m.store.SaveInstance(inst)
		m.appendConsole(id, "ERROR", Tr("[Kurulum Hatası] ", "[Setup Error] ")+err.Error())
		m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
		return err
	}

	inst.Status = models.StatusOffline
	inst.LastError = ""
	_ = m.store.SaveInstance(inst)
	m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
	return nil
}

func (m *Manager) IsRunning(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.procs[id]
	return ok
}

func (m *Manager) Start(id string) error {
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return fmt.Errorf("uygulama kapaniyor, sunucu baslatilamaz")
	}
	if _, running := m.procs[id]; running {
		m.mu.Unlock()
		return fmt.Errorf("sunucu zaten calisiyor")
	}
	m.mu.Unlock()

	if inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX && !inst.EULAAccepted {
		return fmt.Errorf("Minecraft EULA onaylanmadan sunucu baslatilamaz")
	}

	// Ensure eula.txt, offline/online authentication, and custom skin settings stay synced
	if inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX && inst.EULAAccepted {
		_ = os.WriteFile(filepath.Join(inst.Path, "eula.txt"), []byte("# SekaiLab MC\neula=true\n"), 0o644)
	}
	_ = SyncServerSettings(inst)

	if !hasRunnableServerArtifact(inst) {
		if inst.Engine == models.EngineBDS {
			return fmt.Errorf("bedrock_server bulunamadi, once kurulumu calistirin")
		}
		return fmt.Errorf("server.jar bulunamadi, once motor kurulumunu calistirin")
	}

	if inst.Engine != models.EngineBDS {
		if _, jErr := m.ensureJavaForInstance(context.Background(), inst, func(msg string) {
			m.appendConsole(id, "INFO", Tr("[Bağımlılık] ", "[Dependencies] ")+msg)
		}); jErr != nil {
			return jErr
		}
	}

	cmd, err := m.buildStartCommand(inst)
	if err != nil {
		return err
	}
	if os.Getenv("SEKAILAB_SKIP_AUTO_UPDATE") != "1" && os.Getenv("SEKAILINK_SKIP_AUTO_UPDATE") != "1" {
		if inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur || inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
			updCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			if cnt, updErr := RefreshManagedPackages(updCtx, inst, false, func(msg string) {
				m.appendConsole(id, "INFO", Tr("[Güncelleme] ", "[Update] ")+msg)
			}); updErr != nil {
				m.appendConsole(id, "WARN", fmt.Sprintf(Tr("[Güncelleme] Paket kontrolü atlandı (çevrimiçi değil): %v", "[Update] Package check skipped (offline): %v"), updErr))
			} else if cnt > 0 {
				m.appendConsole(id, "INFO", fmt.Sprintf(Tr("[Güncelleme] %d paket en güncel sürüme güncellendi.", "[Update] Updated %d package(s) to latest release."), cnt))
			}
			cancel()
		}
	}
	cmd.Dir = inst.Path
	configureCmdWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("sunucu sureci baslatilamadi: %w", err)
	}

	proc := &runningProc{
		cmd:       cmd,
		stdin:     stdin,
		startedAt: time.Now(),
		stopCh:    make(chan struct{}),
	}

	m.mu.Lock()
	m.procs[id] = proc
	m.mu.Unlock()

	cs := m.getConsole(id)
	cs.mu.Lock()
	cs.players = make(map[string]models.PlayerInfo)
	cs.tps = 20.0
	cs.mu.Unlock()

	inst.Status = models.StatusStarting
	inst.LastError = ""
	_ = m.store.SaveInstance(inst)
	m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
	m.appendConsole(id, "INFO", fmt.Sprintf(Tr("[SekaiLab MC] Sunucu başlatılıyor (%s %s)...", "[SekaiLab MC] Starting server (%s %s)..."), inst.Engine, inst.MCVersion))

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		m.readStream(id, stdout, "INFO")
	}()
	go func() {
		defer wg.Done()
		m.readStream(id, stderr, "WARN")
	}()

	go func() {
		wg.Wait()
		waitErr := cmd.Wait()
		close(proc.stopCh)

		m.mu.Lock()
		delete(m.procs, id)
		wasStopping := proc.stopping
		lanCancel := proc.lanCancel
		proc.lanCancel = nil
		m.mu.Unlock()
		if lanCancel != nil {
			lanCancel()
		}
		if proc.cmd.Process != nil {
			ClearProcessMetrics(int32(proc.cmd.Process.Pid))
		}

		cs.mu.Lock()
		cs.players = make(map[string]models.PlayerInfo)
		cs.mu.Unlock()

		latest, err := m.store.GetInstance(id)
		if err != nil {
			return
		}
		if waitErr != nil && !wasStopping {
			latest.Status = models.StatusError
			errReason := extractCrashSummary(cs)
			if errReason != "" {
				latest.LastError = fmt.Sprintf("%s (%v)", errReason, waitErr)
			} else {
				latest.LastError = waitErr.Error()
			}
			m.appendConsole(id, "ERROR", fmt.Sprintf(Tr("[SekaiLab MC] Sunucu beklenmedik şekilde kapandı: %s", "[SekaiLab MC] Server stopped unexpectedly: %s"), latest.LastError))
		} else {
			latest.Status = models.StatusOffline
			m.appendConsole(id, "INFO", Tr("[SekaiLab MC] Sunucu durduruldu.", "[SekaiLab MC] Server stopped."))
		}
		_ = m.store.SaveInstance(latest)
		m.broadcast(id, models.WSMessage{Type: "status", Data: latest.Status})

		m.mu.Lock()
		shuttingDown := m.shuttingDown
		m.mu.Unlock()
		if latest.AutoRestart && !wasStopping && !shuttingDown && waitErr != nil {
			m.appendConsole(id, "INFO", Tr("[SekaiLab MC] Auto-Restart aktif, 3 saniye içinde yeniden başlatılıyor...", "[SekaiLab MC] Auto-Restart enabled, restarting in 3 seconds..."))
			time.Sleep(3 * time.Second)
			_ = m.Start(id)
		}
	}()

	return nil
}

func (m *Manager) buildStartCommand(inst models.ServerInstance) (*exec.Cmd, error) {
	if inst.Engine == models.EngineBDS {
		exeName := "bedrock_server"
		if runtime.GOOS == "windows" {
			exeName = "bedrock_server.exe"
		}
		bin := filepath.Join(inst.Path, exeName)
		if _, err := os.Stat(bin); err != nil {
			return nil, fmt.Errorf("bedrock_server bulunamadi, once kurulumu calistirin")
		}
		cmd := exec.Command(bin)
		if runtime.GOOS == "linux" {
			cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+inst.Path)
		}
		return cmd, nil
	}

	cfg := m.store.GetConfig()
	javaInfo, reqMajor, sufficient := DetectJavaForInstance(inst.MCVersion, inst.JavaPath, cfg.JavaPath, m.store.DataDir())
	if !javaInfo.Detected {
		return nil, fmt.Errorf("%s", Tr("Java bulunamadı! Bağımlılık kurulumu gerekli", "Java not found! Dependency setup required"))
	}
	if !sufficient {
		if IsEnglish() {
			return nil, fmt.Errorf("Java %d+ required for Minecraft %s (found: Java %d).", reqMajor, inst.MCVersion, javaInfo.Major)
		}
		return nil, fmt.Errorf("Minecraft %s için Java %d+ gerekli (bulunan: Java %d).", inst.MCVersion, reqMajor, javaInfo.Major)
	}

	args := buildJVMArgs(inst.MemoryMB, inst.JVMPreset, javaInfo.Major, inst.Engine)
	args = append(args, buildServerExtraJVMArgs(inst, m.store.DataDir())...)

	if inst.Engine == models.EngineNeoForge {
		argsFile := findNeoForgeArgsFile(inst.Path)
		if argsFile != "" {
			args = append(args, "@"+argsFile, "nogui")
			cmd := exec.Command(javaInfo.Path, args...)
			if env := javaEnvForBinary(javaInfo.Path); len(env) > 0 {
				cmd.Env = env
			}
			return cmd, nil
		}
	}

	jarPath := filepath.Join(inst.Path, "server.jar")
	if _, err := os.Stat(jarPath); err != nil {
		return nil, fmt.Errorf("server.jar bulunamadi, once motor kurulumunu calistirin")
	}
	args = append(args, "-jar", jarPath)
	if inst.Engine != models.EnginePowerNukkitX {
		args = append(args, "nogui")
	}
	cmd := exec.Command(javaInfo.Path, args...)
	if env := javaEnvForBinary(javaInfo.Path); len(env) > 0 {
		cmd.Env = env
	}
	return cmd, nil
}

func buildJVMArgs(memoryMB int, preset models.JVMPreset, javaMajor int, eng models.EngineType) []string {
	if memoryMB < 512 {
		memoryMB = 512
	}
	xms := memoryMB / 2
	if memoryMB <= 3072 && xms > 1024 {
		xms = 1024
	}
	if xms < 512 {
		xms = 512
	}
	base := []string{
		fmt.Sprintf("-Xms%dM", xms),
		fmt.Sprintf("-Xmx%dM", memoryMB),
		"-Dfile.encoding=UTF-8",
		"-Dstdout.encoding=UTF-8",
		"-Dstderr.encoding=UTF-8",
		"-Dsun.stdout.encoding=UTF-8",
		"-Dsun.stderr.encoding=UTF-8",
		"-Djava.awt.headless=true",
		"-DPaper.IgnoreJavaVersion=true",
	}
	if eng == models.EnginePowerNukkitX {
		base = append(base,
			"--add-opens", "java.base/java.lang=ALL-UNNAMED",
			"--add-opens", "java.base/java.io=ALL-UNNAMED",
			"--add-opens", "java.base/java.net=ALL-UNNAMED",
		)
	}
	switch preset {
	case models.JVMAikar:
		g1New := "30"
		g1MaxNew := "40"
		g1Region := "8M"
		if memoryMB <= 4096 {
			g1New = "25"
			g1MaxNew = "35"
			g1Region = "4M"
		} else if memoryMB >= 12288 {
			g1New = "40"
			g1MaxNew = "50"
			g1Region = "16M"
		}
		args := []string{
			"-XX:+UseG1GC",
			"-XX:+ParallelRefProcEnabled",
			"-XX:MaxGCPauseMillis=100",
			"-XX:+UnlockExperimentalVMOptions",
			"-XX:+DisableExplicitGC",
			"-XX:G1NewSizePercent=" + g1New,
			"-XX:G1MaxNewSizePercent=" + g1MaxNew,
			"-XX:G1HeapRegionSize=" + g1Region,
			"-XX:G1ReservePercent=20",
			"-XX:G1HeapWastePercent=5",
			"-XX:G1MixedGCCountTarget=4",
			"-XX:InitiatingHeapOccupancyPercent=15",
			"-XX:G1MixedGCLiveThresholdPercent=90",
			"-XX:G1RSetUpdatingPauseTimePercent=5",
			"-XX:SurvivorRatio=32",
			"-XX:+PerfDisableSharedMem",
			"-XX:MaxTenuringThreshold=1",
		}
		if memoryMB > 3072 {
			args = append(args, "-XX:+AlwaysPreTouch")
		}
		return append(base, args...)
	case models.JVMZGC:
		zgcArgs := []string{"-XX:+UseZGC"}
		if javaMajor > 0 && javaMajor < 24 {
			zgcArgs = append(zgcArgs, "-XX:+ZGenerational")
		}
		if memoryMB > 3072 {
			zgcArgs = append(zgcArgs, "-XX:+AlwaysPreTouch")
		}
		return append(base, zgcArgs...)
	default:
		return base
	}
}

func geyserWebrtcPort(inst models.ServerInstance) int {
	bp := inst.CrossPlay.BedrockPort
	if bp <= 0 {
		bp = inst.BedrockPort
	}
	if bp <= 0 {
		bp = 19132
	}
	wp := bp + 1
	if wp == inst.JavaPort {
		wp++
	}
	if wp > 65535 {
		wp = 19133
		if wp == inst.JavaPort || wp == bp {
			wp = 19134
		}
	}
	return wp
}

func resolveWritableTmpDir(dataDir string) string {
	candidates := make([]string, 0, 2)
	if DetectPlatformMode() == "android" {
		if envTmp := strings.TrimSpace(os.Getenv("TMPDIR")); envTmp != "" {
			cleanSlash := filepath.ToSlash(filepath.Clean(envTmp))
			if cleanSlash != "/tmp" && !strings.HasPrefix(cleanSlash, "/tmp/") {
				candidates = append(candidates, envTmp)
			}
		}
	} else {
		if sysTmp := strings.TrimSpace(os.TempDir()); sysTmp != "" {
			candidates = append(candidates, sysTmp)
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		candidates = append(candidates, filepath.Join(dataDir, "tmp"))
	}
	for _, dir := range candidates {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		if probe, pErr := os.CreateTemp(dir, ".writecheck-*"); pErr == nil {
			name := probe.Name()
			_ = probe.Close()
			_ = os.Remove(name)
			return dir
		}
	}
	return ""
}

func buildServerExtraJVMArgs(inst models.ServerInstance, dataDir string) []string {
	var extra []string
	if tmpDir := resolveWritableTmpDir(dataDir); tmpDir != "" {
		extra = append(extra,
			"-Djava.io.tmpdir="+tmpDir,
			"-Djna.tmpdir="+tmpDir,
			"-Dio.netty.native.workdir="+tmpDir,
		)
	}
	if DetectPlatformMode() == "android" {
		extra = append(extra, "-Dio.netty.transport.noNative=true")
	}
	if inst.CrossPlay.Enabled &&
		inst.Engine != models.EngineBDS &&
		inst.Engine != models.EnginePowerNukkitX &&
		inst.Engine != models.EngineVanilla {
		extra = append(extra,
			"-DgeyserTransport=both",
			fmt.Sprintf("-DgeyserWebrtcPort=%d", geyserWebrtcPort(inst)),
		)
	}
	return extra
}

func extractCrashSummary(cs *consoleState) string {
	cs.mu.RLock()
	defer cs.mu.RUnlock()

	isStackFrame := func(s string) bool {
		return strings.HasPrefix(s, "at ") || strings.HasPrefix(s, "... ") || strings.HasPrefix(s, "Suppressed:")
	}

	var specificCause, errFallback, plainFallback string
	for i := len(cs.lines) - 1; i >= 0; i-- {
		txt := strings.TrimSpace(cs.lines[i].Text)
		if txt == "" ||
			strings.HasPrefix(txt, "[SekaiLab MC]") ||
			strings.HasPrefix(txt, "[SekaiLink MC]") ||
			strings.HasPrefix(txt, "[Kurulum]") ||
			strings.HasPrefix(txt, "[Setup]") ||
			strings.HasPrefix(txt, "[Güncelleme]") ||
			strings.HasPrefix(txt, "[Update]") ||
			strings.HasPrefix(txt, "[Bağımlılık]") ||
			strings.HasPrefix(txt, "[Dependencies]") ||
			isStackFrame(txt) {
			continue
		}
		if plainFallback == "" {
			plainFallback = txt
		}
		lower := strings.ToLower(txt)
		if specificCause == "" && (strings.Contains(lower, "requires ") ||
			strings.HasPrefix(lower, "- mod ") ||
			strings.HasPrefix(lower, "- install ") ||
			strings.Contains(lower, "incompatible mods") ||
			strings.Contains(lower, "missing or unsupported mandatory dependencies") ||
			strings.Contains(lower, "unknowndependencyexception") ||
			strings.Contains(lower, "caused by:") ||
			strings.Contains(lower, "unsupportedclassversionerror") ||
			strings.Contains(lower, "failed to bind") ||
			strings.Contains(lower, "missing ") ||
			strings.Contains(lower, "could not load")) {
			specificCause = txt
			break
		}
		if errFallback == "" && (cs.lines[i].Level == "ERROR" || strings.Contains(lower, "error") || strings.Contains(lower, "exception") || strings.Contains(lower, "failed")) {
			errFallback = txt
		}
	}

	res := firstNonEmpty(specificCause, errFallback, plainFallback)
	if len(res) > 220 {
		return res[:220] + "..."
	}
	return res
}

func findNeoForgeArgsFile(serverDir string) string {
	osArgs := "unix_args.txt"
	if runtime.GOOS == "windows" {
		osArgs = "win_args.txt"
	}
	var match string
	_ = filepath.WalkDir(filepath.Join(serverDir, "libraries", "net", "neoforged", "neoforge"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == osArgs {
			rel, relErr := filepath.Rel(serverDir, path)
			if relErr == nil {
				match = rel
				return filepath.SkipAll
			}
		}
		return nil
	})
	return match
}

func sanitizeConsoleLine(raw []byte) string {
	var text string
	if utf8.Valid(raw) {
		text = string(raw)
	} else {
		text = decodeWindows1254(raw)
	}
	text = ansiEscapeRe.ReplaceAllString(text, "")
	return strings.TrimRight(text, "\r")
}

func decodeWindows1254(raw []byte) string {
	var cp1254Upper = map[byte]rune{
		0x80: '\u20AC', 0x82: '\u201A', 0x83: '\u0192', 0x84: '\u201E',
		0x85: '\u2026', 0x86: '\u2020', 0x87: '\u2021', 0x88: '\u02C6',
		0x89: '\u2030', 0x8A: '\u0160', 0x8B: '\u2039', 0x8C: '\u0152',
		0x91: '\u2018', 0x92: '\u2019', 0x93: '\u201C', 0x94: '\u201D',
		0x95: '\u2022', 0x96: '\u2013', 0x97: '\u2014', 0x98: '\u02DC',
		0x99: '\u2122', 0x9A: '\u0161', 0x9B: '\u203A', 0x9C: '\u0153',
		0x9F: '\u0178',
		0xD0: '\u011E', // Ğ
		0xDD: '\u0130', // İ
		0xDE: '\u015E', // Ş
		0xF0: '\u011F', // ğ
		0xFD: '\u0131', // ı
		0xFE: '\u015F', // ş
	}
	var b strings.Builder
	b.Grow(len(raw) * 2)
	for _, ch := range raw {
		if ch < 0x80 {
			b.WriteByte(ch)
		} else if r, ok := cp1254Upper[ch]; ok {
			b.WriteRune(r)
		} else if ch >= 0xA0 {
			b.WriteRune(rune(ch))
		}
	}
	return b.String()
}

func (m *Manager) readStream(id string, r io.Reader, defaultLevel string) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := sanitizeConsoleLine(scanner.Bytes())
		level := defaultLevel
		upper := strings.ToUpper(line)
		if strings.Contains(upper, "ERROR") || strings.Contains(upper, "EXCEPTION") || strings.Contains(upper, "FATAL") {
			level = "ERROR"
		} else if strings.Contains(upper, "WARN") {
			level = "WARN"
		}
		m.appendConsole(id, level, line)
		m.processLineEvents(id, line)
	}
}

func (m *Manager) processLineEvents(id, line string) {
	if serverReadyRe.MatchString(line) {
		if inst, err := m.store.GetInstance(id); err == nil {
			if inst.Status != models.StatusOnline {
				inst.Status = models.StatusOnline
				_ = m.store.SaveInstance(inst)
				m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
			}
			if inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX && inst.JavaPort > 0 {
				var startLAN bool
				var lanCtx context.Context
				m.mu.Lock()
				if proc, ok := m.procs[id]; ok && proc.lanCancel == nil {
					var cancel context.CancelFunc
					lanCtx, cancel = context.WithCancel(context.Background())
					proc.lanCancel = cancel
					startLAN = true
				}
				m.mu.Unlock()
				if startLAN {
					go RunJavaLANBroadcaster(lanCtx, inst.Name, inst.JavaPort, nil, "")
				}
			}
		}
	}

	if strings.Contains(strings.ToLower(line), "outdated bedrock client") {
		m.appendConsole(id, "WARN", Tr(
			"[SekaiLab MC] İPUCU: Bedrock 2026 sürümleri 26.10, 26.20, 26.30... şeklinde artar (26.3 eski sürümdür, 26.30 değildir!). Telefona yukarıdaki aralıkta (örn. 26.30-26.52) bir Bedrock sürümü kurun.",
			"[SekaiLab MC] TIP: Bedrock 2026 releases increment as 26.10, 26.20, 26.30... (26.3 is older than 26.30!). Install a Bedrock client matching the supported range above.",
		))
	}

	if match := playerJoinRe.FindStringSubmatch(line); len(match) >= 3 {
		name := strings.TrimSpace(firstNonEmpty(match[1], match[2]))
		if name != "" {
			platform := "java"
			if strings.HasPrefix(name, ".") || strings.Contains(line, "Player connected:") {
				platform = "bedrock"
			}
			cs := m.getConsole(id)
			cs.mu.Lock()
			cs.players[name] = models.PlayerInfo{
				Name:     name,
				Platform: platform,
				JoinedAt: time.Now(),
			}
			cs.mu.Unlock()

			m.mu.Lock()
			joinCB := m.onPlayerJoin
			m.mu.Unlock()
			if joinCB != nil {
				if inst, err := m.store.GetInstance(id); err == nil {
					go joinCB(inst, name)
				}
			}
		}
	}

	if match := playerLeaveRe.FindStringSubmatch(line); len(match) >= 3 {
		name := strings.TrimSpace(firstNonEmpty(match[1], match[2]))
		if name != "" {
			cs := m.getConsole(id)
			cs.mu.Lock()
			delete(cs.players, name)
			cs.mu.Unlock()
		}
	}

	if match := tpsLineRe.FindStringSubmatch(line); len(match) >= 2 {
		norm := strings.ReplaceAll(match[1], ",", ".")
		if tps, err := strconv.ParseFloat(norm, 64); err == nil {
			cs := m.getConsole(id)
			cs.mu.Lock()
			cs.tps = tps
			cs.mu.Unlock()
		}
	}
}

func (m *Manager) SendCommand(id, command string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	m.mu.Lock()
	proc, ok := m.procs[id]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("sunucu calismiyor")
	}
	m.appendConsole(id, "CMD", "> "+command)
	_, err := io.WriteString(proc.stdin, command+"\n")
	return err
}

// ApplyLiveProperties pushes changes to settings that Minecraft servers support at runtime
// (gamemode, difficulty, whitelist, Bedrock pvp) when the server is currently running.
func (m *Manager) ApplyLiveProperties(id string, prevProps, nextProps map[string]string) []string {
	if !m.IsRunning(id) {
		return nil
	}
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return nil
	}
	cmds, applied := buildLivePropertyCommands(inst.Engine, prevProps, nextProps)
	for _, cmd := range cmds {
		_ = m.SendCommand(id, cmd)
	}
	return applied
}

func buildLivePropertyCommands(eng models.EngineType, prevProps, nextProps map[string]string) ([]string, []string) {
	var cmds []string
	var applied []string

	gm := strings.ToLower(strings.TrimSpace(nextProps["gamemode"]))
	prevGM := strings.ToLower(strings.TrimSpace(prevProps["gamemode"]))
	if gm != "" && gm != prevGM {
		switch gm {
		case "survival", "creative", "adventure", "spectator":
			cmds = append(cmds, "defaultgamemode "+gm, "gamemode "+gm+" @a")
			applied = append(applied, "gamemode")
		}
	}

	diff := strings.ToLower(strings.TrimSpace(nextProps["difficulty"]))
	prevDiff := strings.ToLower(strings.TrimSpace(prevProps["difficulty"]))
	if diff != "" && diff != prevDiff {
		switch diff {
		case "peaceful", "easy", "normal", "hard":
			cmds = append(cmds, "difficulty "+diff)
			applied = append(applied, "difficulty")
		}
	}

	wl := strings.ToLower(strings.TrimSpace(nextProps["white-list"]))
	prevWL := strings.ToLower(strings.TrimSpace(prevProps["white-list"]))
	if (wl == "true" || wl == "false") && wl != prevWL {
		if eng == models.EngineBDS {
			cmds = append(cmds, "allowlist reload")
			applied = append(applied, "white-list")
		} else if eng != models.EnginePowerNukkitX {
			if wl == "true" {
				cmds = append(cmds, "whitelist on")
			} else {
				cmds = append(cmds, "whitelist off")
			}
			applied = append(applied, "white-list")
		}
	}

	pvp := strings.ToLower(strings.TrimSpace(nextProps["pvp"]))
	prevPvp := strings.ToLower(strings.TrimSpace(prevProps["pvp"]))
	if eng == models.EngineBDS && (pvp == "true" || pvp == "false") && pvp != prevPvp {
		cmds = append(cmds, "gamerule pvp "+pvp)
		applied = append(applied, "pvp")
	}

	return cmds, applied
}

func (m *Manager) Stop(id string) error {
	return m.stopWithTimeout(id, 15*time.Second)
}

func (m *Manager) stopWithTimeout(id string, grace time.Duration) error {
	m.mu.Lock()
	proc, ok := m.procs[id]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	proc.stopping = true
	m.mu.Unlock()

	if inst, err := m.store.GetInstance(id); err == nil {
		inst.Status = models.StatusStopping
		_ = m.store.SaveInstance(inst)
		m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
	}

	if proc.stdin != nil {
		_, _ = io.WriteString(proc.stdin, "stop\n")
		_ = proc.stdin.Close()
	}

	select {
	case <-proc.stopCh:
		return nil
	case <-time.After(grace):
		if proc.cmd != nil && proc.cmd.Process != nil {
			killProcessTree(proc.cmd.Process)
		}
		select {
		case <-proc.stopCh:
		case <-time.After(2 * time.Second):
		}
		return nil
	}
}

func (m *Manager) Restart(id string) error {
	if m.IsRunning(id) {
		if err := m.Stop(id); err != nil {
			return err
		}
	}
	return m.Start(id)
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	m.shuttingDown = true
	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(serverID string) {
			defer wg.Done()
			_ = m.stopWithTimeout(serverID, 8*time.Second)
		}(id)
	}
	wg.Wait()
}

func (m *Manager) GetMetrics(id string) (models.ServerMetrics, error) {
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return models.ServerMetrics{}, err
	}
	maxPlayers := m.getMaxPlayersCached(inst)

	metrics := models.ServerMetrics{
		ServerID:    id,
		Status:      inst.Status,
		MemoryMaxMB: inst.MemoryMB,
		MaxPlayers:  maxPlayers,
		TPS:         20.0,
		Players:     []models.PlayerInfo{},
	}

	cs := m.getConsole(id)
	cs.mu.RLock()
	metrics.TPS = cs.tps
	for _, p := range cs.players {
		metrics.Players = append(metrics.Players, p)
	}
	metrics.PlayerCount = len(metrics.Players)
	cs.mu.RUnlock()

	m.mu.Lock()
	proc, ok := m.procs[id]
	m.mu.Unlock()
	if ok && proc.cmd.Process != nil {
		metrics.PID = int32(proc.cmd.Process.Pid)
		metrics.UptimeSec = int64(time.Since(proc.startedAt).Seconds())
		cpuPct, memMB := ProbeProcessMetrics(metrics.PID)
		metrics.CPUPercent = cpuPct
		metrics.MemoryUsedMB = memMB
	}
	return metrics, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
