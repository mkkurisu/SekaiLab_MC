package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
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

	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

const maxConsoleBuffer = 1000

var (
	ansiEscapeRe  = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	playerJoinRe  = regexp.MustCompile(`(?i):\s+([A-Za-z0-9_.\- ]{1,32})\s*(?:\[/[^\]]+\])?\s+logged in with entity id|Player connected:\s*([^,]+)`)
	playerLeaveRe = regexp.MustCompile(`(?i):\s+([A-Za-z0-9_.\- ]{1,32})\s+lost connection|Player disconnected:\s*([^,]+)`)
	serverReadyRe  = regexp.MustCompile(`Done \([^)]+\)! For help, type "help"|Server started\.|Listening on /`)
	tpsLineRe      = regexp.MustCompile(`TPS from last 1m, 5m, 15m:\s*\*?([0-9]+(?:[.,][0-9]+)?)`)
	locateResultRe = regexp.MustCompile(`(?i)is at (?:block\s+)?\[?(-?\d+),?\s*(?:~|\(y\?\)|-?\d+),?\s*(-?\d+)\]?`)
	locateFailRe   = regexp.MustCompile(`(?i)could not find|unknown biome|unknown structure|invalid biome|unable to find|no .* within reasonable distance`)
)

// AutoBackupFunc creates an automatic backup for an instance and returns the created metadata plus pruned file count.
type AutoBackupFunc func(inst models.ServerInstance, maxKeep int) (models.BackupInfo, int, error)

// WorldlineSnapshotFunc captures the current world into a new Worldline checkpoint node.
type WorldlineSnapshotFunc func(inst models.ServerInstance, name string) (models.WorldlineNode, error)

var (
	watchdogWindow          = 3 * time.Minute
	watchdogMaxCrashes      = 3
	watchdogHealthyDuration = 60 * time.Second
	watchdogBackoffs        = []time.Duration{3 * time.Second, 6 * time.Second, 12 * time.Second}
	autoBackupCountdownStep = 1 * time.Second
	autoBackupFlushWait     = 2 * time.Second
	spawnPinInitialDelay    = 1500 * time.Millisecond
	spawnPinLocateTimeout   = 6 * time.Second
	ecoCheckInterval        = 15 * time.Second
	ecoIdleUnit             = time.Minute
)

type runningProc struct {
	cmd              *exec.Cmd
	stdin            io.WriteCloser
	startedAt        time.Time
	stopCh           chan struct{}
	waitDoneCh       chan struct{}
	stopping         bool
	lanCancel        context.CancelFunc
	autoBackupCancel context.CancelFunc
	ecoCancel        context.CancelFunc
	lastNonEmptyAt   time.Time
	ecoIdleActive    bool
	lastChatCmdAt    time.Time
	lastReskinAt     map[string]time.Time
	backupMu         sync.Mutex
	locateCh           chan models.SpawnCoords
	locateFailCh       chan struct{}
	spawnPinStarted    bool
	sawApplyingPatches bool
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

	mu                  sync.Mutex
	procs               map[string]*runningProc
	consoles            map[string]*consoleState
	maxPlayersCache     map[string]cachedMaxPlayers
	crashHistory        map[string][]time.Time
	watchdogCancels     map[string]context.CancelFunc
	sleepProxies        map[string]*SleepProxy
	onPlayerJoin        func(inst models.ServerInstance, playerName string)
	onAutoBackup        AutoBackupFunc
	onWorldlineSnapshot WorldlineSnapshotFunc
	onServerStopped     func(inst models.ServerInstance, sessionSec int64)
	onPlayerReskin      ReskinFunc
	shuttingDown        bool
}

// ReskinFunc re-applies an already-assigned skin for a specific player on demand.
type ReskinFunc func(inst models.ServerInstance, playerName string) (skinName string, err error)

var (
	ErrNoAssignedSkin       = errors.New("no assigned skin for player")
	ErrReskinUnsupported    = errors.New("reskin unsupported on this server engine")
	ErrSkinsRestorerMissing = errors.New("skinsrestorer plugin not installed")
)

// SetOnPlayerJoin registers a callback invoked asynchronously whenever a player logs into a running server.
func (m *Manager) SetOnPlayerJoin(fn func(inst models.ServerInstance, playerName string)) {
	m.mu.Lock()
	m.onPlayerJoin = fn
	m.mu.Unlock()
}

// SetOnPlayerReskin registers a callback invoked when a player runs !reskin in game chat.
func (m *Manager) SetOnPlayerReskin(fn ReskinFunc) {
	m.mu.Lock()
	m.onPlayerReskin = fn
	m.mu.Unlock()
}

// SetOnServerStopped registers a hook called when a Minecraft server process exits cleanly or unexpectedly.
func (m *Manager) SetOnServerStopped(fn func(inst models.ServerInstance, sessionSec int64)) {
	m.mu.Lock()
	m.onServerStopped = fn
	m.mu.Unlock()
}

// SetAutoBackupFunc registers the backup creator invoked by scheduled and manual live backups.
func (m *Manager) SetAutoBackupFunc(fn AutoBackupFunc) {
	m.mu.Lock()
	m.onAutoBackup = fn
	m.mu.Unlock()
}

// SetWorldlineSnapshotFunc registers the Worldline checkpoint creator invoked by in-game !zaman chat commands.
func (m *Manager) SetWorldlineSnapshotFunc(fn WorldlineSnapshotFunc) {
	m.mu.Lock()
	m.onWorldlineSnapshot = fn
	m.mu.Unlock()
}

func NewManager(store *storage.Store) *Manager {
	return &Manager{
		store:           store,
		procs:           make(map[string]*runningProc),
		consoles:        make(map[string]*consoleState),
		maxPlayersCache: make(map[string]cachedMaxPlayers),
		crashHistory:    make(map[string][]time.Time),
		watchdogCancels: make(map[string]context.CancelFunc),
		sleepProxies:    make(map[string]*SleepProxy),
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

func isBedrockOnlyEngine(eng models.EngineType) bool {
	return eng == models.EngineBDS || eng == models.EnginePowerNukkitX
}

func usesGeyserCrossPlay(inst models.ServerInstance) bool {
	return inst.CrossPlay.Enabled &&
		!isBedrockOnlyEngine(inst.Engine) &&
		inst.Engine != models.EngineVanilla
}

func effectiveBedrockPort(inst models.ServerInstance) int {
	if inst.CrossPlay.Enabled && inst.CrossPlay.BedrockPort > 0 {
		return inst.CrossPlay.BedrockPort
	}
	return inst.BedrockPort
}

func instanceUDPPorts(inst models.ServerInstance) []int {
	if isBedrockOnlyEngine(inst.Engine) {
		if bp := effectiveBedrockPort(inst); bp > 0 {
			return []int{bp}
		}
		return nil
	}
	if !usesGeyserCrossPlay(inst) {
		return nil
	}
	bp := effectiveBedrockPort(inst)
	wp := geyserWebrtcPort(inst)
	var ports []int
	if bp > 0 {
		ports = append(ports, bp)
	}
	if wp > 0 && wp != bp {
		ports = append(ports, wp)
	}
	return ports
}

func nextFreePort(start int, used map[int]bool) int {
	if start <= 0 {
		start = 25565
	}
	for p := start; p <= 65535; p++ {
		if !used[p] {
			return p
		}
	}
	return start
}

func nextFreeCrossPlayBedrockPort(start, javaPort int, used map[int]bool) int {
	if start <= 0 {
		start = 19132
	}
	for p := start; p <= 65534; p++ {
		if used[p] {
			continue
		}
		wp := geyserWebrtcPort(models.ServerInstance{
			JavaPort:    javaPort,
			BedrockPort: p,
			CrossPlay: models.CrossPlayConfig{
				Enabled:     true,
				BedrockPort: p,
			},
		})
		if !used[wp] {
			return p
		}
	}
	return nextFreePort(start, used)
}

func probeTCPPortFree(port int) error {
	lnAny, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return err
	}
	_ = lnAny.Close()
	lnLocal, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	_ = lnLocal.Close()
	return nil
}

func probeUDPPortFree(port int) error {
	pcAny, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return err
	}
	_ = pcAny.Close()
	pcLocal, err := net.ListenPacket("udp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	_ = pcLocal.Close()
	return nil
}

func (m *Manager) checkPortConflicts(inst models.ServerInstance) error {
	wantJava := !isBedrockOnlyEngine(inst.Engine)
	jPort := inst.JavaPort
	bPort := effectiveBedrockPort(inst)
	myUDPPorts := instanceUDPPorts(inst)
	webrtcPort := 0
	if usesGeyserCrossPlay(inst) {
		webrtcPort = geyserWebrtcPort(inst)
	}

	m.mu.Lock()
	activeIDs := make([]string, 0, len(m.procs)+len(m.sleepProxies))
	seen := make(map[string]bool)
	for otherID := range m.procs {
		if otherID != inst.ID && !seen[otherID] {
			seen[otherID] = true
			activeIDs = append(activeIDs, otherID)
		}
	}
	for otherID := range m.sleepProxies {
		if otherID != inst.ID && !seen[otherID] {
			seen[otherID] = true
			activeIDs = append(activeIDs, otherID)
		}
	}
	m.mu.Unlock()

	for _, otherID := range activeIDs {
		other, err := m.store.GetInstance(otherID)
		if err != nil {
			continue
		}
		if wantJava && jPort > 0 && !isBedrockOnlyEngine(other.Engine) && other.JavaPort == jPort {
			return fmt.Errorf("%s", Tr(
				fmt.Sprintf("Port çakışması: TCP %d portu zaten '%s' (%s) sunucusu tarafından kullanılıyor. Sunucu ayarlarından farklı bir Java portu seçin.", jPort, other.Name, other.ID),
				fmt.Sprintf("Port conflict: TCP port %d is already in use by server '%s' (%s). Choose a different Java port in Server Settings.", jPort, other.Name, other.ID),
			))
		}
		if len(myUDPPorts) > 0 {
			otherUDPPorts := instanceUDPPorts(other)
			for _, p := range myUDPPorts {
				for _, op := range otherUDPPorts {
					if p == op {
						if p == webrtcPort && p != bPort {
							return fmt.Errorf("%s", Tr(
								fmt.Sprintf("Port çakışması: Geyser NetherNet UDP %d portu zaten '%s' (%s) sunucusu tarafından kullanılıyor. Sunucu ayarlarından farklı bir Bedrock portu seçin.", p, other.Name, other.ID),
								fmt.Sprintf("Port conflict: Geyser NetherNet UDP port %d is already in use by server '%s' (%s). Choose a different Bedrock port in Server Settings.", p, other.Name, other.ID),
							))
						}
						return fmt.Errorf("%s", Tr(
							fmt.Sprintf("Port çakışması: UDP %d portu zaten '%s' (%s) sunucusu tarafından kullanılıyor. Sunucu ayarlarından farklı bir Bedrock portu seçin.", p, other.Name, other.ID),
							fmt.Sprintf("Port conflict: UDP port %d is already in use by server '%s' (%s). Choose a different Bedrock port in Server Settings.", p, other.Name, other.ID),
						))
					}
				}
			}
		}
	}

	allInstances := m.store.ListInstances()
	if wantJava && jPort > 0 {
		if err := probeTCPPortFree(jPort); err != nil {
			conflictName := ""
			for _, other := range allInstances {
				if other.ID != inst.ID && !isBedrockOnlyEngine(other.Engine) && other.JavaPort == jPort {
					conflictName = other.Name
					break
				}
			}
			if conflictName != "" {
				return fmt.Errorf("%s", Tr(
					fmt.Sprintf("TCP %d portu sistemde kullanımda (olasılıkla '%s' sunucusu): %v", jPort, conflictName, err),
					fmt.Sprintf("TCP port %d is already bound on this host (possibly '%s'): %v", jPort, conflictName, err),
				))
			}
			return fmt.Errorf("%s", Tr(
				fmt.Sprintf("TCP %d portu başka bir işlem tarafından kullanılıyor: %v", jPort, err),
				fmt.Sprintf("TCP port %d is already in use by another process: %v", jPort, err),
			))
		}
	}
	for _, p := range myUDPPorts {
		if err := probeUDPPortFree(p); err != nil {
			conflictName := ""
			for _, other := range allInstances {
				if other.ID == inst.ID {
					continue
				}
				for _, op := range instanceUDPPorts(other) {
					if op == p {
						conflictName = other.Name
						break
					}
				}
				if conflictName != "" {
					break
				}
			}
			if conflictName != "" {
				if p == webrtcPort && p != bPort {
					return fmt.Errorf("%s", Tr(
						fmt.Sprintf("Geyser NetherNet UDP %d portu sistemde kullanımda (olasılıkla '%s' sunucusu): %v", p, conflictName, err),
						fmt.Sprintf("Geyser NetherNet UDP port %d is already bound on this host (possibly '%s'): %v", p, conflictName, err),
					))
				}
				return fmt.Errorf("%s", Tr(
					fmt.Sprintf("UDP %d portu sistemde kullanımda (olasılıkla '%s' sunucusu): %v", p, conflictName, err),
					fmt.Sprintf("UDP port %d is already bound on this host (possibly '%s'): %v", p, conflictName, err),
				))
			}
			if p == webrtcPort && p != bPort {
				return fmt.Errorf("%s", Tr(
					fmt.Sprintf("Geyser NetherNet UDP %d portu başka bir işlem tarafından kullanılıyor: %v", p, err),
					fmt.Sprintf("Geyser NetherNet UDP port %d is already in use by another process: %v", p, err),
				))
			}
			return fmt.Errorf("%s", Tr(
				fmt.Sprintf("UDP %d portu başka bir işlem tarafından kullanılıyor: %v", p, err),
				fmt.Sprintf("UDP port %d is already in use by another process: %v", p, err),
			))
		}
	}
	return nil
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
	usedJava := make(map[int]bool)
	usedBedrock := make(map[int]bool)
	for _, ex := range m.store.ListInstances() {
		if ex.JavaPort > 0 {
			usedJava[ex.JavaPort] = true
		}
		if ex.BedrockPort > 0 {
			usedBedrock[ex.BedrockPort] = true
		}
		if ex.CrossPlay.BedrockPort > 0 {
			usedBedrock[ex.CrossPlay.BedrockPort] = true
		}
		// Geyser 2.12+ with transport=both also binds BedrockPort+1 (NetherNet WebRTC UDP).
		if usesGeyserCrossPlay(ex) {
			if wp := geyserWebrtcPort(ex); wp > 0 {
				usedBedrock[wp] = true
			}
		}
	}
	if req.JavaPort <= 0 {
		req.JavaPort = 25565
	}
	if usedJava[req.JavaPort] {
		req.JavaPort = nextFreePort(req.JavaPort, usedJava)
	}

	bPort := req.BedrockPort
	if req.CrossPlay.Enabled && req.CrossPlay.BedrockPort > 0 {
		bPort = req.CrossPlay.BedrockPort
	}
	if bPort <= 0 {
		bPort = 19132
	}
	if usesGeyserCrossPlay(req) {
		probe := req
		probe.BedrockPort = bPort
		probe.CrossPlay.BedrockPort = bPort
		wp := geyserWebrtcPort(probe)
		if usedBedrock[bPort] || usedBedrock[wp] {
			bPort = nextFreeCrossPlayBedrockPort(bPort, req.JavaPort, usedBedrock)
		}
	} else if usedBedrock[bPort] {
		bPort = nextFreePort(bPort, usedBedrock)
	}
	req.BedrockPort = bPort
	req.CrossPlay.BedrockPort = bPort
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
	req.SpawnBiome = strings.TrimSpace(req.SpawnBiome)
	if req.AutoBackup.IntervalMinutes == 0 && req.AutoBackup.MaxKeep == 0 && !req.AutoBackup.Enabled && !req.AutoBackup.AnnounceInGame {
		req.AutoBackup = models.AutoBackupConfig{
			Enabled:         false,
			IntervalMinutes: 30,
			MaxKeep:         5,
			AnnounceInGame:  true,
		}
	} else {
		if req.AutoBackup.IntervalMinutes <= 0 {
			req.AutoBackup.IntervalMinutes = 30
		} else {
			req.AutoBackup.IntervalMinutes = clampAutoBackupInterval(req.AutoBackup.IntervalMinutes)
		}
		if req.AutoBackup.MaxKeep < 0 {
			req.AutoBackup.MaxKeep = 0
		}
	}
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
	m.cancelWatchdog(id)
	m.mu.Lock()
	delete(m.crashHistory, id)
	m.mu.Unlock()
	return m.startInternal(id, false)
}

func (m *Manager) startInternal(id string, fromWatchdog bool) error {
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

	m.stopSleepProxy(id)

	if inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX && !inst.EULAAccepted {
		return fmt.Errorf("Minecraft EULA onaylanmadan sunucu baslatilamaz")
	}

	// Ensure eula.txt, offline/online authentication, and custom skin settings stay synced
	if inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX && inst.EULAAccepted {
		_ = os.WriteFile(filepath.Join(inst.Path, "eula.txt"), []byte("# SekaiLab MC\neula=true\n"), 0o644)
	}
	_ = SyncServerSettings(inst)

	if err := m.checkPortConflicts(inst); err != nil {
		return err
	}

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
	if os.Getenv("SEKAILAB_SKIP_AUTO_UPDATE") != "1" {
		if inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur || inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
			updCtx, cancel := context.WithTimeout(context.Background(), preStartOverallTimeout)
			if cnt, updErr := RefreshManagedPackages(updCtx, inst, false, func(msg string) {
				m.appendConsole(id, "INFO", Tr("[Güncelleme] ", "[Update] ")+msg)
			}); updErr != nil {
				m.appendConsole(id, "WARN", fmt.Sprintf(Tr("[Güncelleme] Ağ yavaş veya çevrimdışı (%v); mevcut yerel JAR dosyalarıyla başlatılıyor.", "[Update] Network slow or offline (%v); starting immediately with local JARs."), updErr))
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
		cmd:            cmd,
		stdin:          stdin,
		startedAt:      time.Now(),
		stopCh:         make(chan struct{}),
		waitDoneCh:     make(chan struct{}),
		lastNonEmptyAt: time.Now(),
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
		sawPatches := proc.sawApplyingPatches
		lanCancel := proc.lanCancel
		proc.lanCancel = nil
		autoBackupCancel := proc.autoBackupCancel
		proc.autoBackupCancel = nil
		ecoCancel := proc.ecoCancel
		proc.ecoCancel = nil
		m.mu.Unlock()
		if lanCancel != nil {
			lanCancel()
		}
		if autoBackupCancel != nil {
			autoBackupCancel()
		}
		if ecoCancel != nil {
			ecoCancel()
		}
		if proc.cmd != nil && proc.cmd.Process != nil {
			ClearProcessMetrics(int32(proc.cmd.Process.Pid))
		}

		cs.mu.Lock()
		cs.players = make(map[string]models.PlayerInfo)
		cs.mu.Unlock()

		latest, err := m.store.GetInstance(id)
		if err != nil {
			close(proc.waitDoneCh)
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

			if (latest.Engine == models.EnginePaper || latest.Engine == models.EnginePurpur) &&
				isCorruptPaperPatchFailure(sawPatches, errReason, latest.LastError) {
				if cleaned := cleanCorruptPaperPatchCache(latest.Path); len(cleaned) > 0 {
					m.appendConsole(id, "WARN", fmt.Sprintf(
						Tr("[SekaiLab MC] Paper/Purpur yama (Applying patches) hatası nedeniyle bozuk önbellek klasörleri temizlendi (%s). Bir sonraki başlatmada temiz indirilip yamalanacaktır.",
							"[SekaiLab MC] Cleaned corrupted Paper/Purpur patch cache (%s) after a patch failure. The next start will re-download and apply patches cleanly."),
						strings.Join(cleaned, ", "),
					))
				}
			}
		} else {
			latest.Status = models.StatusOffline
			m.appendConsole(id, "INFO", Tr("[SekaiLab MC] Sunucu durduruldu.", "[SekaiLab MC] Server stopped."))
		}
		_ = m.store.SaveInstance(latest)
		m.broadcast(id, models.WSMessage{Type: "status", Data: latest.Status})

		m.mu.Lock()
		stopCB := m.onServerStopped
		m.mu.Unlock()
		if stopCB != nil && latest.Status != models.StatusSleeping {
			sessionSec := int64(time.Since(proc.startedAt).Seconds())
			if sessionSec < 0 {
				sessionSec = 0
			}
			stopCB(latest, sessionSec)
		}
		close(proc.waitDoneCh)

		m.mu.Lock()
		shuttingDown := m.shuttingDown
		m.mu.Unlock()
		if latest.AutoRestart && !wasStopping && !shuttingDown && waitErr != nil {
			m.scheduleWatchdogRestart(id, time.Since(proc.startedAt))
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
			if tmpDir := resolveWritableTmpDir(m.store.DataDir()); tmpDir != "" {
				baseEnv := cmd.Env
				if len(baseEnv) == 0 {
					baseEnv = os.Environ()
				}
				cmd.Env = mergeCmdEnv(baseEnv, "TMPDIR", tmpDir)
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
	if tmpDir := resolveWritableTmpDir(m.store.DataDir()); tmpDir != "" {
		baseEnv := cmd.Env
		if len(baseEnv) == 0 {
			baseEnv = os.Environ()
		}
		cmd.Env = mergeCmdEnv(baseEnv, "TMPDIR", tmpDir)
	}
	return cmd, nil
}

func mergeCmdEnv(base []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		if strings.HasPrefix(kv, prefix) {
			out = append(out, prefix+val)
			replaced = true
		} else {
			out = append(out, kv)
		}
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}

func isCorruptPaperPatchFailure(sawPatches bool, summary, lastErr string) bool {
	if sawPatches {
		return true
	}
	combined := strings.ToLower(summary + " " + lastErr)
	return strings.Contains(combined, "applying patches") ||
		strings.Contains(combined, "failed to extract") ||
		strings.Contains(combined, "hash mismatch") ||
		strings.Contains(combined, "zipexception")
}

// cleanCorruptPaperPatchCache removes Paperclip's cache/ and versions/ directories without touching worlds, plugins, or server configs.
func cleanCorruptPaperPatchCache(serverDir string) []string {
	var cleaned []string
	for _, sub := range []string{"cache", "versions"} {
		target := filepath.Join(serverDir, sub)
		if info, err := os.Stat(target); err == nil && info.IsDir() {
			if os.RemoveAll(target) == nil {
				cleaned = append(cleaned, sub)
			}
		}
	}
	return cleaned
}

func buildJVMArgs(memoryMB int, preset models.JVMPreset, javaMajor int, eng models.EngineType) []string {
	if memoryMB < 512 {
		memoryMB = 512
	}
	xms := memoryMB / 2
	if DetectPlatformMode() == "android" {
		if xms > 512 {
			xms = 512
		}
		if xms < 256 {
			xms = 256
		}
	} else {
		if memoryMB <= 3072 && xms > 1024 {
			xms = 1024
		}
		if xms < 512 {
			xms = 512
		}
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
	lowerLine := strings.ToLower(line)
	m.mu.Lock()
	var locCh chan models.SpawnCoords
	var locFailCh chan struct{}
	if proc, ok := m.procs[id]; ok {
		locCh = proc.locateCh
		locFailCh = proc.locateFailCh
		if strings.Contains(lowerLine, "applying patches") || strings.Contains(lowerLine, "downloading vanilla jar") {
			proc.sawApplyingPatches = true
		} else if strings.Contains(lowerLine, "starting minecraft server") {
			proc.sawApplyingPatches = false
		}
	}
	m.mu.Unlock()

	if locCh != nil {
		if coords, matched := ParseLocateCoords(line); matched {
			select {
			case locCh <- coords:
			default:
			}
		} else if locFailCh != nil && locateFailRe.MatchString(line) {
			select {
			case locFailCh <- struct{}{}:
			default:
			}
		}
	}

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
			m.mu.Lock()
			proc, hasProc := m.procs[id]
			needAutoBackup := hasProc && proc.autoBackupCancel == nil
			needEco := hasProc && proc.ecoCancel == nil && inst.Eco.Enabled
			needSpawnPin := hasProc && !inst.SpawnPinned && !proc.spawnPinStarted &&
				(strings.TrimSpace(inst.SpawnBiome) != "" || inst.SpawnCoords != nil)
			if hasProc {
				proc.lastNonEmptyAt = time.Now()
				proc.sawApplyingPatches = false
			}
			if needSpawnPin {
				proc.spawnPinStarted = true
			}
			m.mu.Unlock()
			if needAutoBackup {
				m.ReloadAutoBackup(id)
			}
			if needEco {
				m.ReloadEcoMonitor(id)
			}
			if needSpawnPin {
				go m.runFirstBootSpawnPin(id, proc)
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
			restoreTick := false
			if proc, ok := m.procs[id]; ok {
				proc.lastNonEmptyAt = time.Now()
				if proc.ecoIdleActive {
					proc.ecoIdleActive = false
					restoreTick = true
				}
			}
			m.mu.Unlock()
			if restoreTick {
				_ = m.SendCommand(id, "tick rate 20")
				m.appendConsole(id, "INFO", Tr(
					"[Eco] Oyuncu bağlandı — tick rate 20 TPS değerine geri döndürüldü.",
					"[Eco] Player joined — tick rate restored to 20 TPS.",
				))
			}
			if joinCB != nil {
				if inst, err := m.store.GetInstance(id); err == nil {
					go joinCB(inst, name)
				}
			}
			go m.maybeSendOPJoinHints(id, name)
		}
	}

	if match := playerLeaveRe.FindStringSubmatch(line); len(match) >= 3 {
		name := strings.TrimSpace(firstNonEmpty(match[1], match[2]))
		if name != "" {
			cs := m.getConsole(id)
			cs.mu.Lock()
			delete(cs.players, name)
			remaining := len(cs.players)
			cs.mu.Unlock()
			if remaining == 0 {
				m.mu.Lock()
				if proc, ok := m.procs[id]; ok {
					proc.lastNonEmptyAt = time.Now()
				}
				m.mu.Unlock()
			}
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

	m.maybeDispatchChatCommand(id, line)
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
	if strings.HasPrefix(command, "!") {
		if normCmd, normArg, matched := parseBangCommand(command); matched {
			m.appendConsole(id, "CMD", "> "+command)
			go m.executeChatCommand(id, "", normCmd, normArg)
			return nil
		}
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
	m.cancelWatchdog(id)
	wasSleeping := m.stopSleepProxy(id)

	m.mu.Lock()
	proc, ok := m.procs[id]
	if !ok {
		m.mu.Unlock()
		if wasSleeping {
			if inst, err := m.store.GetInstance(id); err == nil && inst.Status == models.StatusSleeping {
				inst.Status = models.StatusOffline
				_ = m.store.SaveInstance(inst)
				m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
			}
		}
		return nil
	}
	proc.stopping = true
	autoBackupCancel := proc.autoBackupCancel
	proc.autoBackupCancel = nil
	ecoCancel := proc.ecoCancel
	proc.ecoCancel = nil
	m.mu.Unlock()
	if autoBackupCancel != nil {
		autoBackupCancel()
	}
	if ecoCancel != nil {
		ecoCancel()
	}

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
	case <-time.After(grace):
		if proc.cmd != nil && proc.cmd.Process != nil {
			killProcessTree(proc.cmd.Process)
		}
		select {
		case <-proc.stopCh:
		case <-time.After(2 * time.Second):
		}
	}
	if proc.waitDoneCh != nil {
		select {
		case <-proc.waitDoneCh:
		case <-time.After(5 * time.Second):
		}
	}
	return nil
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
	wdCancels := make([]context.CancelFunc, 0, len(m.watchdogCancels))
	for id, c := range m.watchdogCancels {
		if c != nil {
			wdCancels = append(wdCancels, c)
		}
		delete(m.watchdogCancels, id)
	}
	proxies := make([]*SleepProxy, 0, len(m.sleepProxies))
	for id, sp := range m.sleepProxies {
		if sp != nil {
			proxies = append(proxies, sp)
		}
		delete(m.sleepProxies, id)
	}
	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	m.mu.Unlock()

	for _, c := range wdCancels {
		c()
	}
	for _, sp := range proxies {
		sp.Close()
	}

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
	if ok && proc.cmd != nil && proc.cmd.Process != nil {
		metrics.PID = int32(proc.cmd.Process.Pid)
		metrics.UptimeSec = int64(time.Since(proc.startedAt).Seconds())
		cpuPct, memMB := ProbeProcessMetrics(metrics.PID)
		metrics.CPUPercent = cpuPct
		metrics.MemoryUsedMB = memMB
	}
	return metrics, nil
}

var watchdogStarter func(m *Manager, id string) error

func clampAutoBackupInterval(min int) int {
	if min < 5 {
		return 5
	}
	if min > 1440 {
		return 1440
	}
	return min
}

func (m *Manager) cancelWatchdog(id string) {
	m.mu.Lock()
	cancel := m.watchdogCancels[id]
	delete(m.watchdogCancels, id)
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *Manager) scheduleWatchdogRestart(id string, uptime time.Duration) {
	now := time.Now()

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return
	}
	if prev := m.watchdogCancels[id]; prev != nil {
		prev()
		delete(m.watchdogCancels, id)
	}
	if uptime >= watchdogHealthyDuration {
		m.crashHistory[id] = nil
	}
	cutoff := now.Add(-watchdogWindow)
	recent := make([]time.Time, 0, len(m.crashHistory[id])+1)
	for _, ts := range m.crashHistory[id] {
		if ts.After(cutoff) {
			recent = append(recent, ts)
		}
	}
	recent = append(recent, now)
	m.crashHistory[id] = recent
	crashCount := len(recent)

	if crashCount > watchdogMaxCrashes {
		m.mu.Unlock()
		windowMins := int(watchdogWindow.Minutes())
		if windowMins < 1 {
			windowMins = 1
		}
		if IsEnglish() {
			m.appendConsole(id, "ERROR", fmt.Sprintf("[Watchdog] Server crashed %d times within %d minutes — auto-restart paused to prevent a crash loop. Check logs and start manually.", crashCount, windowMins))
		} else {
			m.appendConsole(id, "ERROR", fmt.Sprintf("[Watchdog] Sunucu %d dakika içinde %d kez çöktü — sonsuz döngüyü önlemek için otomatik yeniden başlatma duraklatıldı. Lütfen logları kontrol edip manuel başlatın.", windowMins, crashCount))
		}
		return
	}

	idx := crashCount - 1
	if idx >= len(watchdogBackoffs) {
		idx = len(watchdogBackoffs) - 1
	}
	delay := watchdogBackoffs[idx]
	wdCtx, wdCancel := context.WithCancel(context.Background())
	m.watchdogCancels[id] = wdCancel
	m.mu.Unlock()

	delaySec := int(delay.Round(time.Second).Seconds())
	if delaySec < 1 {
		delaySec = 1
	}
	m.appendConsole(id, "WARN", fmt.Sprintf(
		Tr("[Watchdog] Çökme algılandı (deneme %d/%d). %d saniye içinde yeniden başlatılıyor...", "[Watchdog] Crash detected (attempt %d/%d). Restarting in %d seconds..."),
		crashCount, watchdogMaxCrashes, delaySec,
	))

	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-wdCtx.Done():
			return
		case <-timer.C:
		}

		m.mu.Lock()
		delete(m.watchdogCancels, id)
		shuttingDown := m.shuttingDown
		_, alreadyRunning := m.procs[id]
		m.mu.Unlock()
		if shuttingDown || alreadyRunning {
			return
		}
		latest, err := m.store.GetInstance(id)
		if err != nil || !latest.AutoRestart {
			return
		}
		restartFn := watchdogStarter
		var restartErr error
		if restartFn != nil {
			restartErr = restartFn(m, id)
		} else {
			restartErr = m.startInternal(id, true)
		}
		if restartErr != nil {
			m.appendConsole(id, "ERROR", fmt.Sprintf(Tr("[Watchdog] Yeniden başlatma başarısız: %v", "[Watchdog] Auto-restart failed: %v"), restartErr))
		}
	}()
}

// ReloadAutoBackup starts, updates, or cancels the periodic auto-backup loop for a running server.
func (m *Manager) ReloadAutoBackup(id string) {
	inst, err := m.store.GetInstance(id)

	m.mu.Lock()
	proc, ok := m.procs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	prevCancel := proc.autoBackupCancel
	proc.autoBackupCancel = nil

	var newCtx context.Context
	var intervalMin int
	if err == nil && inst.AutoBackup.Enabled && inst.Status == models.StatusOnline {
		var cancel context.CancelFunc
		newCtx, cancel = context.WithCancel(context.Background())
		proc.autoBackupCancel = cancel
		intervalMin = clampAutoBackupInterval(inst.AutoBackup.IntervalMinutes)
	}
	m.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if newCtx != nil {
		go m.runAutoBackupLoop(newCtx, id, intervalMin)
	}
}

func (m *Manager) runAutoBackupLoop(ctx context.Context, id string, intervalMinutes int) {
	ticker := time.NewTicker(time.Duration(intervalMinutes) * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := m.PerformLiveBackup(ctx, id, true); err != nil && ctx.Err() == nil {
				m.appendConsole(id, "WARN", fmt.Sprintf(Tr("[Auto-Backup] Zamanlanmış yedekleme atlandı: %v", "[Auto-Backup] Scheduled backup skipped: %v"), err))
			}
		}
	}
}

func sleepOrCancel(ctx context.Context, stopCh <-chan struct{}, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stopCh:
			return fmt.Errorf("sunucu durduruldu")
		default:
			return nil
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-stopCh:
		return fmt.Errorf("sunucu durduruldu")
	case <-timer.C:
		return nil
	}
}

// PerformLiveBackup announces an optional in-game countdown, flushes world state to disk, creates a backup ZIP, and announces completion.
func (m *Manager) PerformLiveBackup(ctx context.Context, id string, isScheduled bool) (models.BackupInfo, error) {
	m.mu.Lock()
	proc, ok := m.procs[id]
	backupFn := m.onAutoBackup
	m.mu.Unlock()

	if !ok {
		return models.BackupInfo{}, fmt.Errorf("%s", Tr("sunucu çalışmıyor", "server is not running"))
	}
	if backupFn == nil {
		return models.BackupInfo{}, fmt.Errorf("%s", Tr("yedekleme işleyicisi yapılandırılmamış", "backup handler is not configured"))
	}
	if !proc.backupMu.TryLock() {
		return models.BackupInfo{}, fmt.Errorf("%s", Tr("canlı yedekleme zaten devam ediyor", "a live backup is already in progress"))
	}
	defer proc.backupMu.Unlock()

	inst, err := m.store.GetInstance(id)
	if err != nil {
		return models.BackupInfo{}, err
	}

	announce := inst.AutoBackup.AnnounceInGame || !isScheduled
	if announce {
		_ = m.SendCommand(id, "say "+Tr("Kaydet 5 saniye içinde...", "Saving world in 5 seconds..."))
		if err := sleepOrCancel(ctx, proc.stopCh, 2*autoBackupCountdownStep); err != nil {
			return models.BackupInfo{}, err
		}
		for _, n := range []int{3, 2, 1} {
			_ = m.SendCommand(id, fmt.Sprintf("say %d...", n))
			if err := sleepOrCancel(ctx, proc.stopCh, autoBackupCountdownStep); err != nil {
				return models.BackupInfo{}, err
			}
		}
	}

	var info models.BackupInfo
	var pruned int
	err = m.flushWorldAndRun(ctx, id, proc, inst, func(latest models.ServerInstance) error {
		var bErr error
		info, pruned, bErr = backupFn(latest, latest.AutoBackup.MaxKeep)
		return bErr
	})
	if err != nil {
		m.appendConsole(id, "WARN", fmt.Sprintf(Tr("[Auto-Backup] Yedekleme başarısız: %v", "[Auto-Backup] Backup failed: %v"), err))
		return models.BackupInfo{}, err
	}

	sizeMB := float64(info.SizeBytes) / (1024 * 1024)
	if pruned > 0 {
		m.appendConsole(id, "INFO", fmt.Sprintf(
			Tr("[Auto-Backup] Yedek alındı: %s (%.1f MB, %d eski otomatik yedek temizlendi)", "[Auto-Backup] Backup created: %s (%.1f MB, pruned %d old auto-backup(s))"),
			info.Filename, sizeMB, pruned,
		))
	} else {
		m.appendConsole(id, "INFO", fmt.Sprintf(
			Tr("[Auto-Backup] Yedek alındı: %s (%.1f MB)", "[Auto-Backup] Backup created: %s (%.1f MB)"),
			info.Filename, sizeMB,
		))
	}

	if announce {
		_ = m.SendCommand(id, "say "+Tr("Sunucu kaydedildi!", "Server saved!"))
	}
	return info, nil
}

// WithLiveWorldFlush temporarily pauses/flushes world disk saves on a running server while executing fn,
// or executes fn directly when the server is offline.
func (m *Manager) WithLiveWorldFlush(ctx context.Context, id string, fn func(inst models.ServerInstance) error) error {
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	proc, ok := m.procs[id]
	m.mu.Unlock()
	if !ok {
		return fn(inst)
	}
	if !proc.backupMu.TryLock() {
		return fmt.Errorf("%s", Tr("canlı dünya işlemi zaten devam ediyor", "a live world operation is already in progress"))
	}
	defer proc.backupMu.Unlock()
	return m.flushWorldAndRun(ctx, id, proc, inst, fn)
}

func (m *Manager) flushWorldAndRun(ctx context.Context, id string, proc *runningProc, inst models.ServerInstance, fn func(inst models.ServerInstance) error) error {
	switch inst.Engine {
	case models.EngineBDS:
		_ = m.SendCommand(id, "save hold")
		defer func() { _ = m.SendCommand(id, "save resume") }()
	case models.EnginePowerNukkitX:
		_ = m.SendCommand(id, "save-all")
	default:
		_ = m.SendCommand(id, "save-off")
		defer func() { _ = m.SendCommand(id, "save-on") }()
		_ = m.SendCommand(id, "save-all")
	}

	if err := sleepOrCancel(ctx, proc.stopCh, autoBackupFlushWait); err != nil {
		return err
	}
	return fn(inst)
}

// SupportsTickRate reports whether the server engine natively supports `/tick rate <tps>`.
func SupportsTickRate(eng models.EngineType) bool {
	return eng != models.EngineBDS && eng != models.EnginePowerNukkitX
}

func clampEcoIdleMinutes(min int) int {
	if min < 1 {
		return 1
	}
	if min > 240 {
		return 240
	}
	return min
}

func clampEcoTickRate(tps int) int {
	if tps <= 0 {
		return 5
	}
	if tps < 2 {
		return 2
	}
	if tps > 10 {
		return 10
	}
	return tps
}

func (m *Manager) stopSleepProxy(id string) bool {
	m.mu.Lock()
	sp, ok := m.sleepProxies[id]
	if ok {
		delete(m.sleepProxies, id)
	}
	m.mu.Unlock()
	if sp != nil {
		sp.Close()
		return true
	}
	return false
}

// ReloadEcoMonitor starts, updates, or stops the idle Eco monitor loop on a running server.
func (m *Manager) ReloadEcoMonitor(id string) {
	inst, err := m.store.GetInstance(id)

	m.mu.Lock()
	proc, ok := m.procs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	prevCancel := proc.ecoCancel
	proc.ecoCancel = nil
	wasIdleActive := proc.ecoIdleActive
	var newCtx context.Context
	if err == nil && inst.Eco.Enabled && inst.Status == models.StatusOnline {
		var cancel context.CancelFunc
		newCtx, cancel = context.WithCancel(context.Background())
		proc.ecoCancel = cancel
	} else {
		proc.ecoIdleActive = false
	}
	m.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if wasIdleActive && (err != nil || !inst.Eco.Enabled || strings.ToLower(strings.TrimSpace(inst.Eco.Mode)) != "light") {
		_ = m.SendCommand(id, "tick rate 20")
	}
	if newCtx != nil {
		go m.runEcoMonitorLoop(newCtx, id)
	}
}

func (m *Manager) runEcoMonitorLoop(ctx context.Context, id string) {
	ticker := time.NewTicker(ecoCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		inst, err := m.store.GetInstance(id)
		if err != nil || !inst.Eco.Enabled || inst.Status != models.StatusOnline {
			return
		}

		cs := m.getConsole(id)
		cs.mu.RLock()
		playerCount := len(cs.players)
		cs.mu.RUnlock()

		m.mu.Lock()
		proc, ok := m.procs[id]
		if !ok || proc.stopping {
			m.mu.Unlock()
			return
		}
		if playerCount > 0 {
			proc.lastNonEmptyAt = time.Now()
			wasIdle := proc.ecoIdleActive
			proc.ecoIdleActive = false
			m.mu.Unlock()
			if wasIdle && SupportsTickRate(inst.Engine) {
				_ = m.SendCommand(id, "tick rate 20")
			}
			continue
		}
		idleElapsed := time.Since(proc.lastNonEmptyAt)
		idleActive := proc.ecoIdleActive
		m.mu.Unlock()

		threshold := time.Duration(clampEcoIdleMinutes(inst.Eco.IdleMinutes)) * ecoIdleUnit
		if idleElapsed < threshold {
			continue
		}

		mode := strings.ToLower(strings.TrimSpace(inst.Eco.Mode))
		if mode == "" {
			mode = "light"
		}

		switch mode {
		case "sleep":
			m.appendConsole(id, "INFO", Tr(
				"[Eco] Sunucu boşta kaldı — tam uyku moduna (Wake-on-Join) geçiliyor...",
				"[Eco] Server idle — entering full sleep mode (Wake-on-Join)...",
			))
			if err := m.EnterSleepMode(id); err != nil {
				m.appendConsole(id, "WARN", fmt.Sprintf(Tr("[Eco] Uyku moduna geçilemedi: %v", "[Eco] Failed to enter sleep mode: %v"), err))
			}
			return

		case "light":
			if !idleActive && SupportsTickRate(inst.Engine) {
				tps := clampEcoTickRate(inst.Eco.IdleTickRate)
				m.mu.Lock()
				if cur, exists := m.procs[id]; exists && cur == proc {
					cur.ecoIdleActive = true
				}
				m.mu.Unlock()
				_ = m.SendCommand(id, fmt.Sprintf("tick rate %d", tps))
				m.appendConsole(id, "INFO", fmt.Sprintf(
					Tr("[Eco] Oyuncu yok — CPU tasarrufu için tick rate %d TPS değerine düşürüldü.", "[Eco] No players online — tick rate lowered to %d TPS to save CPU."),
					tps,
				))
			}
		}
	}
}

func sleepProxyPorts(inst models.ServerInstance) (javaPort, bedrockPort int) {
	if inst.Engine == models.EngineBDS || inst.Engine == models.EnginePowerNukkitX {
		bp := inst.BedrockPort
		if bp <= 0 {
			bp = 19132
		}
		return 0, bp
	}
	jp := inst.JavaPort
	if jp <= 0 {
		jp = 25565
	}
	bp := 0
	if inst.CrossPlay.Enabled {
		bp = inst.CrossPlay.BedrockPort
		if bp <= 0 {
			bp = inst.BedrockPort
		}
		if bp <= 0 {
			bp = 19132
		}
	}
	return jp, bp
}

// EnterSleepMode stops the active Minecraft process and opens lightweight Wake-on-Join listeners
// on the server's ports so any incoming player connection automatically boots the server.
func (m *Manager) EnterSleepMode(id string) error {
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return err
	}
	m.stopSleepProxy(id)
	if m.IsRunning(id) {
		if err := m.stopWithTimeout(id, 15*time.Second); err != nil {
			return err
		}
		inst, err = m.store.GetInstance(id)
		if err != nil {
			return err
		}
	}

	javaPort, bedrockPort := sleepProxyPorts(inst)
	motd := strings.TrimSpace(inst.Eco.SleepMOTD)
	if motd == "" {
		motd = defaultSleepMOTD
	}
	sp, err := StartSleepProxy(SleepProxyConfig{
		JavaPort:    javaPort,
		BedrockPort: bedrockPort,
		MaxPlayers:  m.getMaxPlayersCached(inst),
		SleepMOTD:   motd,
		ServerName:  inst.Name,
		OnWake: func() {
			m.mu.Lock()
			if cur, ok := m.sleepProxies[id]; ok && cur != nil {
				delete(m.sleepProxies, id)
			}
			m.mu.Unlock()
			m.appendConsole(id, "INFO", Tr(
				"[Eco] Oyuncu bağlantı isteği algılandı — sunucu uyandırılıyor!",
				"[Eco] Incoming player connection detected — waking server!",
			))
			if wErr := m.startInternal(id, false); wErr != nil {
				m.appendConsole(id, "ERROR", fmt.Sprintf(Tr("[Eco] Uyandırma başarısız: %v", "[Eco] Wake-on-join failed: %v"), wErr))
			}
		},
	})
	if err != nil {
		return err
	}

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		sp.Close()
		return fmt.Errorf("uygulama kapaniyor")
	}
	m.sleepProxies[id] = sp
	m.mu.Unlock()

	inst.Status = models.StatusSleeping
	inst.LastError = ""
	_ = m.store.SaveInstance(inst)
	m.broadcast(id, models.WSMessage{Type: "status", Data: inst.Status})
	m.appendConsole(id, "INFO", fmt.Sprintf(
		Tr("[Eco] Uyku Modu aktif (Java:%d / Bedrock:%d) — ilk oyuncu bağlandığında otomatik uyanır.", "[Eco] Sleep Mode active (Java:%d / Bedrock:%d) — will wake automatically when a player joins."),
		javaPort, bedrockPort,
	))
	return nil
}

func parseMCVersionParts(mcVersion string) (p0, p1, p2 int, validOrLatest bool) {
	base, _, _ := strings.Cut(strings.TrimSpace(mcVersion), "-")
	if base == "" || strings.EqualFold(base, "latest") {
		return 0, 0, 0, true
	}
	parts := strings.Split(base, ".")
	v0, err0 := strconv.Atoi(parts[0])
	if err0 != nil {
		return 0, 0, 0, true
	}
	var v1, v2 int
	if len(parts) > 1 {
		v1, _ = strconv.Atoi(parts[1])
	}
	if len(parts) > 2 {
		v2, _ = strconv.Atoi(parts[2])
	}
	return v0, v1, v2, false
}

// UsesSnakeCaseGameRules reports whether the engine/version uses Minecraft 1.21.11+ / 26.x snake_case gamerules.
func UsesSnakeCaseGameRules(eng models.EngineType, mcVersion string) bool {
	if eng == models.EngineBDS || eng == models.EnginePowerNukkitX {
		return false
	}
	p0, p1, p2, latest := parseMCVersionParts(mcVersion)
	if latest || p0 >= 26 {
		return true
	}
	if eng == models.EngineNeoForge {
		return p0 > 21 || (p0 == 21 && p1 >= 11)
	}
	return p0 == 1 && (p1 > 21 || (p1 == 21 && p2 >= 11))
}

// UsesModernTextComponents reports whether Minecraft Java 1.21.5+ / 26.x SNBT click_event/hover_event keys apply.
func UsesModernTextComponents(eng models.EngineType, mcVersion string) bool {
	if eng == models.EngineBDS || eng == models.EnginePowerNukkitX {
		return false
	}
	p0, p1, p2, latest := parseMCVersionParts(mcVersion)
	if latest || p0 >= 26 {
		return true
	}
	if eng == models.EngineNeoForge {
		return p0 > 21 || (p0 == 21 && p1 >= 5)
	}
	return p0 == 1 && (p1 > 21 || (p1 == 21 && p2 >= 5))
}

// BuildSpawnRadiusCommand returns the engine- and version-appropriate gamerule command for spawn spread radius.
func BuildSpawnRadiusCommand(inst models.ServerInstance, radius int) string {
	if inst.Engine == models.EngineBDS || inst.Engine == models.EnginePowerNukkitX {
		return fmt.Sprintf("gamerule spawnradius %d", radius)
	}
	if UsesSnakeCaseGameRules(inst.Engine, inst.MCVersion) {
		return fmt.Sprintf("gamerule respawn_radius %d", radius)
	}
	return fmt.Sprintf("gamerule spawnRadius %d", radius)
}

// BuildLocateCommand builds a biome or structure locate command tailored to the server engine.
func BuildLocateCommand(eng models.EngineType, target string) string {
	clean := strings.TrimSpace(target)
	if clean == "" || eng == models.EnginePowerNukkitX {
		return ""
	}
	isStruct := strings.HasPrefix(clean, "structure:")
	if isStruct {
		clean = strings.TrimSpace(strings.TrimPrefix(clean, "structure:"))
	}
	if clean == "" {
		return ""
	}
	if eng == models.EngineBDS {
		shortName := strings.TrimPrefix(clean, "#")
		shortName = strings.TrimPrefix(shortName, "minecraft:")
		if isStruct {
			return "execute positioned 0 100 0 run locate structure " + shortName
		}
		return "execute positioned 0 100 0 run locate biome " + shortName
	}
	if isStruct {
		return "locate structure " + clean
	}
	return "locate biome " + clean
}

// ParseLocateCoords parses X/Z coordinates from a Minecraft /locate console output line.
func ParseLocateCoords(line string) (models.SpawnCoords, bool) {
	m := locateResultRe.FindStringSubmatch(line)
	if len(m) < 3 {
		return models.SpawnCoords{}, false
	}
	x, errX := strconv.Atoi(m[1])
	z, errZ := strconv.Atoi(m[2])
	if errX != nil || errZ != nil {
		return models.SpawnCoords{}, false
	}
	return models.SpawnCoords{X: x, Y: 100, Z: z}, true
}

func (m *Manager) runFirstBootSpawnPin(id string, proc *runningProc) {
	if err := sleepOrCancel(context.Background(), proc.stopCh, spawnPinInitialDelay); err != nil {
		return
	}

	inst, err := m.store.GetInstance(id)
	if err != nil || inst.SpawnPinned {
		return
	}

	var target *models.SpawnCoords
	if locateCmd := BuildLocateCommand(inst.Engine, inst.SpawnBiome); locateCmd != "" {
		locateCh := make(chan models.SpawnCoords, 1)
		locateFailCh := make(chan struct{}, 1)

		m.mu.Lock()
		curProc, ok := m.procs[id]
		if !ok || curProc != proc {
			m.mu.Unlock()
			return
		}
		proc.locateCh = locateCh
		proc.locateFailCh = locateFailCh
		m.mu.Unlock()

		clearLocate := func() {
			m.mu.Lock()
			if proc.locateCh == locateCh {
				proc.locateCh = nil
			}
			if proc.locateFailCh == locateFailCh {
				proc.locateFailCh = nil
			}
			m.mu.Unlock()
		}

		if err := m.SendCommand(id, locateCmd); err == nil {
			timer := time.NewTimer(spawnPinLocateTimeout)
			select {
			case <-proc.stopCh:
				timer.Stop()
				clearLocate()
				return
			case coords := <-locateCh:
				timer.Stop()
				c := coords
				target = &c
			case <-locateFailCh:
				timer.Stop()
			case <-timer.C:
			}
		}
		clearLocate()
	}

	if target == nil && inst.SpawnCoords != nil {
		c := *inst.SpawnCoords
		target = &c
	}

	latest, err := m.store.GetInstance(id)
	if err != nil || latest.SpawnPinned {
		return
	}

	if target != nil {
		m.mu.Lock()
		curProc, ok := m.procs[id]
		m.mu.Unlock()
		if !ok || curProc != proc {
			return
		}
		_ = m.SendCommand(id, fmt.Sprintf("setworldspawn %d %d %d", target.X, target.Y, target.Z))
		_ = m.SendCommand(id, BuildSpawnRadiusCommand(latest, 2))
		latest.SpawnCoords = target
		latest.SpawnPinned = true
		_ = m.store.SaveInstance(latest)
		m.appendConsole(id, "INFO", fmt.Sprintf(
			Tr("[SekaiLab MC] İlk açılış spawn noktası (%d, %d, %d) olarak sabitlendi (yayılma yarıçapı=2).", "[SekaiLab MC] First-boot world spawn pinned to (%d, %d, %d) (spawn radius=2)."),
			target.X, target.Y, target.Z,
		))
		return
	}

	latest.SpawnPinned = true
	_ = m.store.SaveInstance(latest)
	m.appendConsole(id, "WARN", Tr(
		"[SekaiLab MC] Seçili biyom spawn koordinatı otomatik tespit edilemedi, varsayılan doğal spawn korundu.",
		"[SekaiLab MC] Could not auto-detect target biome coordinates on first boot; keeping default world spawn.",
	))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
