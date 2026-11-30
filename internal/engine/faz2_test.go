package engine

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

func reserveFreeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve tcp port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func reserveFreeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("reserve udp port: %v", err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return port
}

func TestParseChatCommand(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantOK   bool
		wantUser string
		wantCmd  string
		wantArg  string
	}{
		{
			name:     "vanilla chat status",
			line:     "[18:20:01 INFO]: <Steve> !durum",
			wantOK:   true,
			wantUser: "Steve",
			wantCmd:  "status",
		},
		{
			name:     "1.19+ not secure chat worldline",
			line:     "[18:20:02] [Async Chat Thread - #0/INFO]: [Not Secure] <Kurisu> !zaman Boss Oncesi",
			wantOK:   true,
			wantUser: "Kurisu",
			wantCmd:  "worldline",
			wantArg:  "Boss Oncesi",
		},
		{
			name:     "paper rank prefix colon",
			line:     "[18:20:03 INFO]: [Admin] Alex: !yedek",
			wantOK:   true,
			wantUser: "Alex",
			wantCmd:  "backup",
		},
		{
			name:     "bedrock floodgate prefix",
			line:     "NO LOG FILE! - [2026-11-29 18:20:04 INFO] <.BedrockHero> !saat sabah",
			wantOK:   true,
			wantUser: ".BedrockHero",
			wantCmd:  "time",
			wantArg:  "sabah",
		},
		{
			name:     "sekai umbrella command weather",
			line:     "<Kurisu> !sekai hava firtina",
			wantOK:   true,
			wantUser: "Kurisu",
			wantCmd:  "weather",
			wantArg:  "firtina",
		},
		{
			name:     "sekai help bare",
			line:     "<Kurisu> !sekai",
			wantOK:   true,
			wantUser: "Kurisu",
			wantCmd:  "help",
		},
		{
			name:   "ignore server say echo",
			line:   "[18:20:05 INFO]: [Server] !durum",
			wantOK: false,
		},
		{
			name:   "ignore console cmd echo",
			line:   "> say !yedek",
			wantOK: false,
		},
		{
			name:   "ignore regular chat",
			line:   "[18:20:06 INFO]: <Steve> merhaba arkadaslar!",
			wantOK: false,
		},
		{
			name:   "ignore unknown bang command",
			line:   "<Steve> !rank",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, cmd, arg, ok := ParseChatCommand(tc.line)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v, want %v (user=%q cmd=%q arg=%q)", ok, tc.wantOK, u, cmd, arg)
			}
			if !ok {
				return
			}
			if u != tc.wantUser || cmd != tc.wantCmd || arg != tc.wantArg {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", u, cmd, arg, tc.wantUser, tc.wantCmd, tc.wantArg)
			}
		})
	}
}

func TestChatCommandAuthorizationAndDispatch(t *testing.T) {
	srvDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(srvDir, "ops.json"), []byte(`[{"name":"Kurisu","level":4}]`), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "ops.txt"), []byte("HelperTwo\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "sekailab-ops.txt"), []byte("Player2\n"), 0o644)

	inst := models.ServerInstance{
		ID:     "srv-chat",
		Engine: models.EnginePaper,
		Path:   srvDir,
		ChatCommands: &models.ChatCommandsConfig{
			Enabled:        true,
			RequireOP:      true,
			AllowedPlayers: []string{"BuilderFour"},
		},
	}

	if !IsPlayerAuthorizedForChatCmd(inst, "Kurisu") {
		t.Fatalf("expected Kurisu in ops.json to be authorized")
	}
	if !IsPlayerAuthorizedForChatCmd(inst, ".Kurisu") {
		t.Fatalf("expected Floodgate .Kurisu to match ops.json")
	}
	if !IsPlayerAuthorizedForChatCmd(inst, "HelperTwo") {
		t.Fatalf("expected HelperTwo in ops.txt to be authorized")
	}
	if !IsPlayerAuthorizedForChatCmd(inst, "Player2") {
		t.Fatalf("expected Player2 in sekailab-ops.txt to be authorized")
	}
	if !IsPlayerAuthorizedForChatCmd(inst, "builderfour") {
		t.Fatalf("expected case-insensitive BuilderFour in allowedPlayers to be authorized")
	}
	if IsPlayerAuthorizedForChatCmd(inst, "RandomGriefer") {
		t.Fatalf("expected unauthorized player to be rejected")
	}

	inst.ChatCommands.RequireOP = false
	if !IsPlayerAuthorizedForChatCmd(inst, "RandomGriefer") {
		t.Fatalf("expected any player allowed when RequireOP=false")
	}

	inst.ChatCommands.Enabled = false
	if IsPlayerAuthorizedForChatCmd(inst, "Kurisu") {
		t.Fatalf("expected disabled chat commands to reject everyone")
	}

	// Test live dispatch of !zaman through Manager
	prevFlush := autoBackupFlushWait
	autoBackupFlushWait = 10 * time.Millisecond
	t.Cleanup(func() { autoBackupFlushWait = prevFlush })

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inst.ChatCommands = &models.ChatCommandsConfig{Enabled: true, RequireOP: true}
	inst.Status = models.StatusOnline
	_ = store.SaveInstance(inst)

	mgr := NewManager(store)
	rec := &recordingWriteCloser{}
	stopCh := make(chan struct{})
	mgr.mu.Lock()
	mgr.procs[inst.ID] = &runningProc{stdin: rec, stopCh: stopCh}
	mgr.mu.Unlock()
	t.Cleanup(func() { close(stopCh) })

	var snapCalled atomic.Int32
	mgr.SetWorldlineSnapshotFunc(func(s models.ServerInstance, name string) (models.WorldlineNode, error) {
		snapCalled.Add(1)
		return models.WorldlineNode{ID: "wl-test", Name: name, Divergence: "1.130426"}, nil
	})

	mgr.processLineEvents(inst.ID, "[18:22:00 INFO]: <Kurisu> !zaman EJDERHA")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if snapCalled.Load() == 1 && strings.Contains(strings.Join(rec.Snapshot(), "\n"), "Divergence 1.130426") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if snapCalled.Load() != 1 {
		t.Fatalf("expected WorldlineSnapshotFunc called once, got %d (lines=%v)", snapCalled.Load(), rec.Snapshot())
	}
}

func buildTestHandshakePacket(proto int, host string, port uint16, nextState int) []byte {
	var body []byte
	body = appendVarInt(body, 0x00)
	body = appendVarInt(body, proto)
	body = appendVarInt(body, len(host))
	body = append(body, host...)
	var pbuf [2]byte
	binary.BigEndian.PutUint16(pbuf[:], port)
	body = append(body, pbuf[:]...)
	body = appendVarInt(body, nextState)

	var frame []byte
	frame = appendVarInt(frame, len(body))
	frame = append(frame, body...)
	return frame
}

func TestSleepProxyJavaStatusAndWakeOnJoin(t *testing.T) {
	javaPort := reserveFreeTCPPort(t)
	var wakeCount atomic.Int32
	wakeCh := make(chan struct{}, 1)

	sp, err := StartSleepProxy(SleepProxyConfig{
		BindAddr:   "127.0.0.1",
		JavaPort:   javaPort,
		MaxPlayers: 12,
		SleepMOTD:  "Sleep Mode Test MOTD",
		OnWake: func() {
			wakeCount.Add(1)
			select {
			case wakeCh <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("StartSleepProxy failed: %v", err)
	}
	defer sp.Close()

	addr := fmt.Sprintf("127.0.0.1:%d", javaPort)

	// 1) Status Ping (nextState = 1) must reply cleanly and NOT wake server
	conn1, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn1.Write(buildTestHandshakePacket(767, "127.0.0.1", uint16(javaPort), 1))
	_ = writeMCRawPacket(conn1, 0x00, nil) // Status Request

	id, payload, err := readMCPacket(conn1)
	if err != nil || id != 0x00 {
		_ = conn1.Close()
		t.Fatalf("expected status response pkt 0x00, got id=%d err=%v", id, err)
	}
	jsonLen, off, err := readVarInt(bytes.NewReader(payload))
	if err != nil || off+jsonLen > len(payload) {
		_ = conn1.Close()
		t.Fatalf("invalid status json framing: %v", err)
	}
	var statusObj map[string]any
	if err := json.Unmarshal(payload[off:off+jsonLen], &statusObj); err != nil {
		_ = conn1.Close()
		t.Fatalf("status json parse error: %v", err)
	}
	desc := statusObj["description"].(map[string]any)
	if desc["text"] != "Sleep Mode Test MOTD" {
		_ = conn1.Close()
		t.Fatalf("unexpected sleep MOTD: %v", desc["text"])
	}

	var pingPayload [8]byte
	binary.BigEndian.PutUint64(pingPayload[:], 0x0102030405060708)
	_ = writeMCRawPacket(conn1, 0x01, pingPayload[:])
	pongID, pongBody, err := readMCPacket(conn1)
	_ = conn1.Close()
	if err != nil || pongID != 0x01 || !bytes.Equal(pongBody, pingPayload[:]) {
		t.Fatalf("expected exact pong reply, got id=%d err=%v", pongID, err)
	}
	time.Sleep(40 * time.Millisecond)
	if wakeCount.Load() != 0 {
		t.Fatalf("status ping must NOT trigger wake, got wakeCount=%d", wakeCount.Load())
	}

	// 2) Login Start (nextState = 2) must send Disconnect JSON, close socket, release port, and call OnWake once
	conn2, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Close()
	_, _ = conn2.Write(buildTestHandshakePacket(767, "127.0.0.1", uint16(javaPort), 2))
	_ = writeMCStringPacket(conn2, 0x00, "Kurisu")

	discID, discBody, err := readMCPacket(conn2)
	if err != nil || discID != 0x00 {
		t.Fatalf("expected login disconnect pkt 0x00, got id=%d err=%v", discID, err)
	}
	dLen, dOff, err := readVarInt(bytes.NewReader(discBody))
	if err != nil || dOff+dLen > len(discBody) {
		t.Fatalf("invalid disconnect string framing")
	}
	if !strings.Contains(string(discBody[dOff:dOff+dLen]), "uyandiriliyor") {
		t.Fatalf("unexpected disconnect text: %s", string(discBody[dOff:dOff+dLen]))
	}

	select {
	case <-wakeCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Java OnWake callback")
	}
	if wakeCount.Load() != 1 {
		t.Fatalf("expected wakeCount=1, got %d", wakeCount.Load())
	}

	// Verify Java port is immediately free so the waking MC server can bind right away
	rebind, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("expected TCP port %d released synchronously before OnWake, got err=%v", javaPort, err)
	}
	_ = rebind.Close()
}

func TestSleepProxyBedrockPingAndWakeOnJoin(t *testing.T) {
	bedrockPort := reserveFreeUDPPort(t)
	var wakeCount atomic.Int32
	wakeCh := make(chan struct{}, 1)

	sp, err := StartSleepProxy(SleepProxyConfig{
		BindAddr:    "127.0.0.1",
		BedrockPort: bedrockPort,
		MaxPlayers:  8,
		SleepMOTD:   "Bedrock Uyku MOTD",
		OnWake: func() {
			wakeCount.Add(1)
			select {
			case wakeCh <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("StartSleepProxy bedrock failed: %v", err)
	}
	defer sp.Close()

	raddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("127.0.0.1:%d", bedrockPort))
	if err != nil {
		t.Fatal(err)
	}
	client, err := net.DialUDP("udp4", nil, raddr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// 1) RakNet Unconnected Ping (0x01) -> 0x1C Unconnected Pong
	ping := make([]byte, 33)
	ping[0] = 0x01
	binary.BigEndian.PutUint64(ping[1:9], 123456789)
	copy(ping[9:25], raknetOfflineMagic)
	_, _ = client.Write(ping)

	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1024)
	n, err := client.Read(buf)
	if err != nil {
		t.Fatalf("read bedrock pong failed: %v", err)
	}
	if n < 36 || buf[0] != 0x1C || !strings.Contains(string(buf[35:n]), "MCPE;Bedrock Uyku MOTD;") {
		t.Fatalf("unexpected bedrock pong packet: n=%d id=0x%x body=%q", n, buf[0], string(buf[35:n]))
	}
	time.Sleep(40 * time.Millisecond)
	if wakeCount.Load() != 0 {
		t.Fatalf("unconnected ping must NOT wake server")
	}

	// 2) RakNet Open Connection Request 1 (0x05) -> Wake!
	req1 := make([]byte, 32)
	req1[0] = 0x05
	copy(req1[1:17], raknetOfflineMagic)
	req1[17] = 11
	_, _ = client.Write(req1)

	select {
	case <-wakeCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Bedrock OnWake")
	}
	if wakeCount.Load() != 1 {
		t.Fatalf("expected wakeCount=1, got %d", wakeCount.Load())
	}
}

func TestLightEcoModeAndPlayerJoinRestore(t *testing.T) {
	prevCheck := ecoCheckInterval
	prevUnit := ecoIdleUnit
	ecoCheckInterval = 25 * time.Millisecond
	ecoIdleUnit = 50 * time.Millisecond
	t.Cleanup(func() {
		ecoCheckInterval = prevCheck
		ecoIdleUnit = prevUnit
	})

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inst := models.ServerInstance{
		ID:     "srv-eco",
		Engine: models.EnginePaper,
		Path:   t.TempDir(),
		Status: models.StatusOnline,
		Eco: models.EcoConfig{
			Enabled:      true,
			Mode:         "light",
			IdleMinutes:  1,
			IdleTickRate: 5,
		},
	}
	_ = store.SaveInstance(inst)

	mgr := NewManager(store)
	rec := &recordingWriteCloser{}
	stopCh := make(chan struct{})
	mgr.mu.Lock()
	mgr.procs[inst.ID] = &runningProc{
		stdin:          rec,
		stopCh:         stopCh,
		lastNonEmptyAt: time.Now(),
	}
	mgr.mu.Unlock()
	t.Cleanup(func() {
		mgr.mu.Lock()
		if p := mgr.procs[inst.ID]; p != nil && p.ecoCancel != nil {
			p.ecoCancel()
		}
		mgr.mu.Unlock()
		close(stopCh)
	})

	mgr.ReloadEcoMonitor(inst.ID)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(rec.Snapshot(), "\n"), "tick rate 5") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(rec.Snapshot(), "\n"), "tick rate 5") {
		t.Fatalf("expected tick rate 5 command when idle, got: %v", rec.Snapshot())
	}

	// Simulate player joining -> must restore tick rate 20 immediately
	mgr.processLineEvents(inst.ID, "[18:30:00 INFO]: Steve[/127.0.0.1:51234] logged in with entity id 12 at ([world] 0.5, 64.0, 0.5)")
	if !strings.Contains(strings.Join(rec.Snapshot(), "\n"), "tick rate 20") {
		t.Fatalf("expected tick rate 20 restore on player join, got: %v", rec.Snapshot())
	}
}

func TestSyncChatHintsPluginPaperAndDisabled(t *testing.T) {
	srvDir := t.TempDir()
	inst := models.ServerInstance{
		ID:     "paper-hints",
		Engine: models.EnginePaper,
		Path:   srvDir,
		ChatCommands: &models.ChatCommandsConfig{
			Enabled:        true,
			RequireOP:      true,
			AllowedPlayers: []string{"mkkurisu", "Player2"},
		},
	}

	if err := SyncChatHintsPlugin(inst); err != nil {
		t.Fatalf("SyncChatHintsPlugin failed: %v", err)
	}
	jarPath := filepath.Join(srvDir, "plugins", chatHintsJarFilename)
	jarBytes, err := os.ReadFile(jarPath)
	if err != nil || len(jarBytes) == 0 {
		t.Fatalf("expected embedded plugin JAR written at %s: %v", jarPath, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(jarBytes), int64(len(jarBytes)))
	if err != nil {
		t.Fatalf("invalid plugin JAR archive: %v", err)
	}
	var hasPluginYml, hasClass bool
	for _, f := range zr.File {
		if f.Name == "plugin.yml" {
			hasPluginYml = true
		}
		if f.Name == "io/github/mkkurisu/sekailabmc/SekaiLabChatHintsPlugin.class" {
			hasClass = true
		}
	}
	if !hasPluginYml || !hasClass {
		t.Fatalf("expected plugin.yml and SekaiLabChatHintsPlugin.class in JAR, got yml=%v class=%v", hasPluginYml, hasClass)
	}

	allowedRaw, err := os.ReadFile(filepath.Join(srvDir, "plugins", "SekaiLabChatHints", "allowed.txt"))
	if err != nil || !strings.Contains(string(allowedRaw), "mkkurisu\nPlayer2\n") {
		t.Fatalf("expected allowed.txt synced, got err=%v body=%q", err, string(allowedRaw))
	}

	// Disabling ChatCommands alone still keeps JAR for public !reskin if AllowCustomSkins is enabled;
	// disabling both removes plugin JAR cleanly.
	disabledSkins := false
	inst.ChatCommands.Enabled = false
	inst.AllowCustomSkins = &disabledSkins
	if err := SyncChatHintsPlugin(inst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(jarPath); !os.IsNotExist(err) {
		t.Fatalf("expected plugin JAR removed when both ChatCommands and CustomSkins are disabled")
	}
}

func TestReskinSelfOnlyUniversalAccessAndCooldown(t *testing.T) {
	p, cmd, arg, ok := ParseChatCommand("[19:05:00 INFO]: <RegularPlayer> !reskin OtherGuy")
	if !ok || p != "RegularPlayer" || cmd != "reskin" || arg != "" {
		t.Fatalf("expected self-only !reskin parse dropping target arg, got ok=%v p=%q cmd=%q arg=%q", ok, p, cmd, arg)
	}

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inst := models.ServerInstance{
		ID:        "srv-reskin",
		Engine:    models.EnginePaper,
		MCVersion: "1.21.4",
		Path:      t.TempDir(),
		ChatCommands: &models.ChatCommandsConfig{
			Enabled:   false, // Even with OP chat commands off, everyone can use !reskin!
			RequireOP: true,
		},
	}
	_ = store.SaveInstance(inst)

	mgr := NewManager(store)
	rec := &recordingWriteCloser{}
	stopCh := make(chan struct{})
	mgr.mu.Lock()
	mgr.procs[inst.ID] = &runningProc{stdin: rec, stopCh: stopCh}
	mgr.mu.Unlock()
	t.Cleanup(func() { close(stopCh) })

	var mu sync.Mutex
	var calledPlayers []string
	mgr.SetOnPlayerReskin(func(s models.ServerInstance, playerName string) (string, error) {
		mu.Lock()
		calledPlayers = append(calledPlayers, playerName)
		mu.Unlock()
		if playerName == "NoSkinPlayer" {
			return "", ErrNoAssignedSkin
		}
		return "tensura_rimuru", nil
	})

	// Non-OP player executes !reskin (attempting argument should still only target issuer)
	mgr.processLineEvents(inst.ID, "[19:05:01 INFO]: <RegularPlayer> !reskin SomeoneElse")
	// Second immediate call by SAME player should be skipped by 5s per-player cooldown
	mgr.processLineEvents(inst.ID, "[19:05:02 INFO]: <RegularPlayer> !reskin")
	// Different player in same second must NOT be blocked
	mgr.processLineEvents(inst.ID, "[19:05:02 INFO]: <NoSkinPlayer> !reskin")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(calledPlayers)
		mu.Unlock()
		if n >= 2 && strings.Contains(strings.Join(rec.Snapshot(), "\n"), "tellraw NoSkinPlayer") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	gotCalls := append([]string(nil), calledPlayers...)
	mu.Unlock()
	counts := map[string]int{}
	for _, c := range gotCalls {
		counts[c]++
	}
	if len(gotCalls) != 2 || counts["RegularPlayer"] != 1 || counts["NoSkinPlayer"] != 1 {
		t.Fatalf("unexpected reskin calls: %v", gotCalls)
	}
	joined := strings.Join(rec.Snapshot(), "\n")
	if !strings.Contains(joined, "tellraw RegularPlayer") || !strings.Contains(joined, "tensura_rimuru") {
		t.Fatalf("expected private tellraw success to RegularPlayer, got:\n%s", joined)
	}
	if !strings.Contains(joined, "tellraw NoSkinPlayer") {
		t.Fatalf("expected private tellraw warning to NoSkinPlayer, got:\n%s", joined)
	}
}

func TestParseBareBangAndTellrawVersions(t *testing.T) {
	u, cmd, _, ok := ParseChatCommand("[19:00:00 INFO]: <Kurisu> !")
	if !ok || u != "Kurisu" || cmd != "help" {
		t.Fatalf("expected bare ! to trigger help for Kurisu, got ok=%v user=%q cmd=%q", ok, u, cmd)
	}

	modernCmd := BuildOPHelpTellrawCommand(models.ServerInstance{
		Engine:    models.EnginePaper,
		MCVersion: "26.2",
	}, "Kurisu")
	if !strings.Contains(modernCmd, `"click_event"`) || !strings.Contains(modernCmd, `"command":"!durum"`) || !strings.HasPrefix(modernCmd, "tellraw Kurisu [") {
		t.Fatalf("unexpected 26.2 SNBT tellraw command: %s", modernCmd)
	}

	legacyCmd := BuildOPHelpTellrawCommand(models.ServerInstance{
		Engine:    models.EnginePaper,
		MCVersion: "1.21.4",
	}, "Kurisu")
	if !strings.Contains(legacyCmd, `"clickEvent"`) || !strings.Contains(legacyCmd, `"value":"!durum"`) {
		t.Fatalf("unexpected 1.21.4 legacy tellraw command: %s", legacyCmd)
	}

	bdsCmd := BuildOPHelpTellrawCommand(models.ServerInstance{
		Engine:    models.EngineBDS,
		MCVersion: "1.21.50",
	}, "Xbox User")
	if !strings.HasPrefix(bdsCmd, `tellraw "Xbox User" {"rawtext":`) {
		t.Fatalf("unexpected BDS tellraw command: %s", bdsCmd)
	}
}

func TestCleanCorruptPaperPatchCacheAndAndroidXms(t *testing.T) {
	srvDir := t.TempDir()
	for _, d := range []string{"cache", "versions", "world", "plugins", "worldlines"} {
		if err := os.MkdirAll(filepath.Join(srvDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(srvDir, d, "marker.dat"), []byte("data"), 0o644)
	}

	cleaned := cleanCorruptPaperPatchCache(srvDir)
	if len(cleaned) != 2 {
		t.Fatalf("expected cache & versions cleaned, got %v", cleaned)
	}
	for _, removed := range []string{"cache", "versions"} {
		if _, err := os.Stat(filepath.Join(srvDir, removed)); !os.IsNotExist(err) {
			t.Fatalf("expected %s directory removed", removed)
		}
	}
	for _, kept := range []string{"world", "plugins", "worldlines"} {
		if _, err := os.Stat(filepath.Join(srvDir, kept, "marker.dat")); err != nil {
			t.Fatalf("expected %s/marker.dat preserved: %v", kept, err)
		}
	}

	t.Setenv("SEKAILAB_PLATFORM", "android")
	args := buildJVMArgs(4096, models.JVMStandard, 21, models.EnginePaper)
	foundXms512 := false
	for _, a := range args {
		if a == "-Xms512M" {
			foundXms512 = true
			break
		}
	}
	if !foundXms512 {
		t.Fatalf("expected Android -Xms512M cap, got %v", args)
	}
}
