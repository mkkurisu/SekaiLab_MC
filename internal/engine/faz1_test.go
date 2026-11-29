package engine

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
	"github.com/FutureGadgetLab/sekailab-mc/internal/storage"
)

type recordingWriteCloser struct {
	mu    sync.Mutex
	lines []string
	buf   bytes.Buffer
}

func (r *recordingWriteCloser) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf.Write(p)
	for {
		s := r.buf.String()
		idx := strings.IndexByte(s, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(s[:idx], "\r")
		if line != "" {
			r.lines = append(r.lines, line)
		}
		r.buf.Reset()
		r.buf.WriteString(s[idx+1:])
	}
	return len(p), nil
}

func (r *recordingWriteCloser) Close() error { return nil }

func (r *recordingWriteCloser) Snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.lines))
	copy(out, r.lines)
	return out
}

func TestBuildSpawnRadiusCommandVersions(t *testing.T) {
	cases := []struct {
		name string
		inst models.ServerInstance
		want string
	}{
		{
			name: "paper 26.2",
			inst: models.ServerInstance{Engine: models.EnginePaper, MCVersion: "26.2"},
			want: "gamerule respawn_radius 2",
		},
		{
			name: "paper 1.21.11",
			inst: models.ServerInstance{Engine: models.EnginePaper, MCVersion: "1.21.11"},
			want: "gamerule respawn_radius 2",
		},
		{
			name: "paper 1.21.4",
			inst: models.ServerInstance{Engine: models.EnginePaper, MCVersion: "1.21.4"},
			want: "gamerule spawnRadius 2",
		},
		{
			name: "neoforge 21.11.0-beta",
			inst: models.ServerInstance{Engine: models.EngineNeoForge, MCVersion: "21.11.0-beta"},
			want: "gamerule respawn_radius 2",
		},
		{
			name: "neoforge 21.1.1",
			inst: models.ServerInstance{Engine: models.EngineNeoForge, MCVersion: "21.1.1"},
			want: "gamerule spawnRadius 2",
		},
		{
			name: "bds",
			inst: models.ServerInstance{Engine: models.EngineBDS, MCVersion: "1.21.50"},
			want: "gamerule spawnradius 2",
		},
		{
			name: "powernukkitx",
			inst: models.ServerInstance{Engine: models.EnginePowerNukkitX, MCVersion: "2.0.0"},
			want: "gamerule spawnradius 2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BuildSpawnRadiusCommand(tc.inst, 2); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseLocateCoords(t *testing.T) {
	cases := []struct {
		line  string
		ok    bool
		wantX int
		wantZ int
	}{
		{"[09:55:23 INFO]: The nearest minecraft:cherry_grove is at [232, ~, -344] (512 blocks away)", true, 232, -344},
		{"The nearest cherry_grove is at [232 ~ -344] (512 blocks away)", true, 232, -344},
		{"The nearest village is at [120, 96, -80] (140 blocks away)", true, 120, -80},
		{"The nearest village is at block -140, (y?), 220", true, -140, 220},
		{"Could not find a biome within reasonable distance", false, 0, 0},
	}
	for _, tc := range cases {
		got, ok := ParseLocateCoords(tc.line)
		if ok != tc.ok {
			t.Fatalf("line %q: ok=%v, want %v", tc.line, ok, tc.ok)
		}
		if ok && (got.X != tc.wantX || got.Y != 100 || got.Z != tc.wantZ) {
			t.Fatalf("line %q: got %+v, want X=%d Y=100 Z=%d", tc.line, got, tc.wantX, tc.wantZ)
		}
	}
}

func TestFirstBootSpawnPinFlow(t *testing.T) {
	prevDelay, prevTimeout := spawnPinInitialDelay, spawnPinLocateTimeout
	spawnPinInitialDelay = 5 * time.Millisecond
	spawnPinLocateTimeout = 2 * time.Second
	t.Cleanup(func() {
		spawnPinInitialDelay = prevDelay
		spawnPinLocateTimeout = prevTimeout
	})

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store)
	inst, err := mgr.CreateServer(models.ServerInstance{
		Name:       "Cherry Test",
		Engine:     models.EnginePaper,
		MCVersion:  "26.2",
		SpawnBiome: "minecraft:cherry_grove",
	})
	if err != nil {
		t.Fatal(err)
	}

	sink := &recordingWriteCloser{}
	proc := &runningProc{
		stdin:     sink,
		startedAt: time.Now(),
		stopCh:    make(chan struct{}),
	}
	mgr.mu.Lock()
	mgr.procs[inst.ID] = proc
	mgr.mu.Unlock()
	t.Cleanup(func() { close(proc.stopCh) })

	mgr.processLineEvents(inst.ID, `Done (1.234s)! For help, type "help"`)

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		cmds := sink.Snapshot()
		if len(cmds) > 0 && cmds[0] == "locate biome minecraft:cherry_grove" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cmds := sink.Snapshot()
	if len(cmds) == 0 || cmds[0] != "locate biome minecraft:cherry_grove" {
		t.Fatalf("expected locate command, got %+v", cmds)
	}

	mgr.processLineEvents(inst.ID, `The nearest minecraft:cherry_grove is at [144, ~, -256] (290 blocks away)`)

	deadline = time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if latest, gErr := store.GetInstance(inst.ID); gErr == nil && latest.SpawnPinned {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	cmds = sink.Snapshot()
	wantCmds := []string{
		"locate biome minecraft:cherry_grove",
		"setworldspawn 144 100 -256",
		"gamerule respawn_radius 2",
	}
	if len(cmds) != len(wantCmds) {
		t.Fatalf("expected commands %v, got %v", wantCmds, cmds)
	}
	for i := range wantCmds {
		if cmds[i] != wantCmds[i] {
			t.Fatalf("cmd[%d] = %q, want %q", i, cmds[i], wantCmds[i])
		}
	}

	saved, err := store.GetInstance(inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.SpawnPinned || saved.SpawnCoords == nil || saved.SpawnCoords.X != 144 || saved.SpawnCoords.Z != -256 {
		t.Fatalf("unexpected persisted spawn metadata: %+v", saved)
	}

	// Trigger serverReadyRe a second time — must not re-send locate/setworldspawn
	mgr.mu.Lock()
	proc.spawnPinStarted = false
	mgr.mu.Unlock()
	mgr.processLineEvents(inst.ID, `Done (0.5s)! For help, type "help"`)
	time.Sleep(25 * time.Millisecond)
	if after := sink.Snapshot(); len(after) != len(wantCmds) {
		t.Fatalf("expected no duplicate commands after SpawnPinned=true, got %v", after)
	}
}

func TestPerformLiveBackupJavaAndBDS(t *testing.T) {
	prevStep, prevFlush := autoBackupCountdownStep, autoBackupFlushWait
	autoBackupCountdownStep = 5 * time.Millisecond
	autoBackupFlushWait = 5 * time.Millisecond
	t.Cleanup(func() {
		autoBackupCountdownStep = prevStep
		autoBackupFlushWait = prevFlush
	})

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store)

	var backupCalls atomic.Int32
	mgr.SetAutoBackupFunc(func(inst models.ServerInstance, maxKeep int) (models.BackupInfo, int, error) {
		n := backupCalls.Add(1)
		return models.BackupInfo{
			Filename:  inst.ActiveWorld + "_auto_20261129_120000.zip",
			WorldName: inst.ActiveWorld,
			SizeBytes: int64(2048 * n),
			CreatedAt: time.Now(),
		}, 1, nil
	})

	// 1. Paper with in-game announcement
	javaInst, err := mgr.CreateServer(models.ServerInstance{
		Name:      "Java Backup",
		Engine:    models.EnginePaper,
		MCVersion: "26.2",
		AutoBackup: models.AutoBackupConfig{
			Enabled:         true,
			IntervalMinutes: 15,
			MaxKeep:         5,
			AnnounceInGame:  true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	javaSink := &recordingWriteCloser{}
	javaProc := &runningProc{stdin: javaSink, startedAt: time.Now(), stopCh: make(chan struct{})}
	mgr.mu.Lock()
	mgr.procs[javaInst.ID] = javaProc
	mgr.mu.Unlock()
	t.Cleanup(func() { close(javaProc.stopCh) })

	bkp, err := mgr.PerformLiveBackup(context.Background(), javaInst.ID, true)
	if err != nil {
		t.Fatalf("Java PerformLiveBackup failed: %v", err)
	}
	if bkp.Filename == "" {
		t.Fatalf("expected backup filename")
	}
	jCmds := javaSink.Snapshot()
	if len(jCmds) < 8 || !strings.HasPrefix(jCmds[0], "say ") || jCmds[4] != "save-off" || jCmds[5] != "save-all" || jCmds[6] != "save-on" || !strings.HasPrefix(jCmds[7], "say ") {
		t.Fatalf("unexpected Java command sequence: %v", jCmds)
	}
	if jCmds[1] != "say 3..." || jCmds[2] != "say 2..." || jCmds[3] != "say 1..." {
		t.Fatalf("expected clean countdown say messages without prefix, got %v", jCmds[1:4])
	}
	for _, idx := range []int{0, 1, 2, 3, 7} {
		if strings.Contains(jCmds[idx], "[SekaiLab MC]") {
			t.Fatalf("expected no [SekaiLab MC] prefix in in-game say command %d: %q", idx, jCmds[idx])
		}
	}

	// 2. BDS with AnnounceInGame=false scheduled backup
	bdsInst, err := mgr.CreateServer(models.ServerInstance{
		Name:   "BDS Backup",
		Engine: models.EngineBDS,
		AutoBackup: models.AutoBackupConfig{
			Enabled:         true,
			IntervalMinutes: 30,
			MaxKeep:         3,
			AnnounceInGame:  false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	bdsSink := &recordingWriteCloser{}
	bdsProc := &runningProc{stdin: bdsSink, startedAt: time.Now(), stopCh: make(chan struct{})}
	mgr.mu.Lock()
	mgr.procs[bdsInst.ID] = bdsProc
	mgr.mu.Unlock()
	t.Cleanup(func() { close(bdsProc.stopCh) })

	if _, err := mgr.PerformLiveBackup(context.Background(), bdsInst.ID, true); err != nil {
		t.Fatalf("BDS PerformLiveBackup failed: %v", err)
	}
	bCmds := bdsSink.Snapshot()
	if len(bCmds) != 2 || bCmds[0] != "save hold" || bCmds[1] != "save resume" {
		t.Fatalf("expected [save hold, save resume] for quiet BDS backup, got %v", bCmds)
	}
}

func TestWatchdogCrashLoopProtection(t *testing.T) {
	prevWin, prevMax, prevHealthy, prevBackoffs, prevStarter := watchdogWindow, watchdogMaxCrashes, watchdogHealthyDuration, watchdogBackoffs, watchdogStarter
	watchdogWindow = 2 * time.Second
	watchdogMaxCrashes = 3
	watchdogHealthyDuration = 500 * time.Millisecond
	watchdogBackoffs = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}

	var restarts atomic.Int32
	watchdogStarter = func(_ *Manager, _ string) error {
		restarts.Add(1)
		return nil
	}
	t.Cleanup(func() {
		watchdogWindow = prevWin
		watchdogMaxCrashes = prevMax
		watchdogHealthyDuration = prevHealthy
		watchdogBackoffs = prevBackoffs
		watchdogStarter = prevStarter
	})

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(store)
	inst, err := mgr.CreateServer(models.ServerInstance{
		Name:        "Watchdog Server",
		Engine:      models.EnginePaper,
		MCVersion:   "26.2",
		AutoRestart: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Crashes 1..3 trigger Watchdog restart
	for i := 1; i <= 3; i++ {
		mgr.scheduleWatchdogRestart(inst.ID, 50*time.Millisecond)
		deadline := time.Now().Add(500 * time.Millisecond)
		for restarts.Load() < int32(i) && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if restarts.Load() != int32(i) {
			t.Fatalf("crash %d: expected restarts=%d, got %d", i, i, restarts.Load())
		}
	}

	// Crash 4 inside window must pause Watchdog instead of triggering restart 4
	mgr.scheduleWatchdogRestart(inst.ID, 50*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	if restarts.Load() != 3 {
		t.Fatalf("expected Watchdog to pause on 4th crash, restarts=%d", restarts.Load())
	}

	cs := mgr.getConsole(inst.ID)
	cs.mu.RLock()
	hasPauseErr := false
	for _, line := range cs.lines {
		if line.Level == "ERROR" && strings.Contains(line.Text, "[Watchdog]") {
			hasPauseErr = true
			break
		}
	}
	cs.mu.RUnlock()
	if !hasPauseErr {
		t.Fatalf("expected Watchdog crash-loop pause ERROR log in console")
	}

	// Healthy uptime (>= watchdogHealthyDuration) resets crash counter
	mgr.scheduleWatchdogRestart(inst.ID, 600*time.Millisecond)
	deadline := time.Now().Add(500 * time.Millisecond)
	for restarts.Load() < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if restarts.Load() != 4 {
		t.Fatalf("expected healthy uptime to reset crash counter and restart, restarts=%d", restarts.Load())
	}
}
