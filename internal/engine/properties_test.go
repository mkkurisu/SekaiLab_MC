package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

func TestReadWriteProperties(t *testing.T) {
	dir := t.TempDir()
	props := DefaultJavaProperties()
	props["motd"] = "SekaiLab Test"
	props["max-players"] = "42"

	if err := WriteProperties(dir, props); err != nil {
		t.Fatalf("WriteProperties failed: %v", err)
	}
	loaded, err := ReadProperties(dir)
	if err != nil {
		t.Fatalf("ReadProperties failed: %v", err)
	}
	if loaded["motd"] != "SekaiLab Test" || loaded["max-players"] != "42" {
		t.Fatalf("unexpected loaded properties: %+v", loaded)
	}
}

func TestSyncOfflineMode(t *testing.T) {
	// 1. Java + Geyser Cross-Play
	javaDir := t.TempDir()
	geyserCfg := filepath.Join(javaDir, "plugins", "Geyser-Spigot", "config.yml")
	if err := os.MkdirAll(filepath.Dir(geyserCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(geyserCfg, []byte("remote:\n  address: auto\n  port: 25565\n  auth-type: floodgate\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	inst := models.ServerInstance{
		Engine:      models.EnginePaper,
		Path:        javaDir,
		OfflineMode: true,
		CrossPlay:   models.CrossPlayConfig{Enabled: true, Floodgate: true},
	}
	if err := SyncOfflineMode(inst); err != nil {
		t.Fatalf("SyncOfflineMode(true) failed: %v", err)
	}
	props, _ := ReadProperties(javaDir)
	if props["online-mode"] != "false" || props["enforce-secure-profile"] != "false" {
		t.Fatalf("expected offline java props, got online-mode=%q enforce-secure-profile=%q", props["online-mode"], props["enforce-secure-profile"])
	}
	rawYml, _ := os.ReadFile(geyserCfg)
	if !strings.Contains(string(rawYml), "auth-type: floodgate") {
		t.Fatalf("expected Geyser auth-type: floodgate even with offline Java mode when Floodgate is enabled, got:\n%s", string(rawYml))
	}

	// Switch Floodgate off while keeping OfflineMode true -> Geyser falls back to auth-type: offline
	inst.CrossPlay.Floodgate = false
	if err := SyncOfflineMode(inst); err != nil {
		t.Fatalf("SyncOfflineMode(offline fallback) failed: %v", err)
	}
	rawYml, _ = os.ReadFile(geyserCfg)
	if !strings.Contains(string(rawYml), "auth-type: offline") {
		t.Fatalf("expected Geyser auth-type: offline without Floodgate, got:\n%s", string(rawYml))
	}

	// Switch back to Premium + Floodgate
	inst.OfflineMode = false
	inst.CrossPlay.Floodgate = true
	if err := SyncOfflineMode(inst); err != nil {
		t.Fatalf("SyncOfflineMode(false) failed: %v", err)
	}
	props, _ = ReadProperties(javaDir)
	if props["online-mode"] != "true" || props["enforce-secure-profile"] != "true" {
		t.Fatalf("expected online java props, got online-mode=%q enforce-secure-profile=%q", props["online-mode"], props["enforce-secure-profile"])
	}
	rawYml, _ = os.ReadFile(geyserCfg)
	if !strings.Contains(string(rawYml), "auth-type: floodgate") {
		t.Fatalf("expected Geyser auth-type: floodgate, got:\n%s", string(rawYml))
	}

	// 2. BDS
	bdsDir := t.TempDir()
	bdsInst := models.ServerInstance{Engine: models.EngineBDS, Path: bdsDir, OfflineMode: true}
	if err := SyncOfflineMode(bdsInst); err != nil {
		t.Fatalf("BDS SyncOfflineMode failed: %v", err)
	}
	bdsProps, _ := ReadProperties(bdsDir)
	if bdsProps["online-mode"] != "false" {
		t.Fatalf("expected BDS online-mode=false, got %q", bdsProps["online-mode"])
	}

	// 3. PowerNukkitX
	pnxDir := t.TempDir()
	pnxInst := models.ServerInstance{Engine: models.EnginePowerNukkitX, Path: pnxDir, OfflineMode: true}
	if err := SyncOfflineMode(pnxInst); err != nil {
		t.Fatalf("PNX SyncOfflineMode failed: %v", err)
	}
	pnxProps, _ := ReadProperties(pnxDir)
	if pnxProps["xbox-auth"] != "off" {
		t.Fatalf("expected PNX xbox-auth=off, got %q", pnxProps["xbox-auth"])
	}
}

func TestOptimizeLowLagPropertiesAndTurkishTPS(t *testing.T) {
	javaDir := t.TempDir()
	initial := DefaultJavaProperties()
	initial["view-distance"] = "20"
	initial["sync-chunk-writes"] = "true"
	if err := WriteProperties(javaDir, initial); err != nil {
		t.Fatal(err)
	}

	props, err := OptimizeLowLagProperties(models.ServerInstance{
		Engine: models.EnginePaper,
		Path:   javaDir,
	})
	if err != nil {
		t.Fatalf("OptimizeLowLagProperties(Java) failed: %v", err)
	}
	if props["view-distance"] != "8" || props["simulation-distance"] != "6" || props["sync-chunk-writes"] != "false" {
		t.Fatalf("expected optimized java properties, got %+v", props)
	}

	bdsDir := t.TempDir()
	bdsProps, err := OptimizeLowLagProperties(models.ServerInstance{
		Engine: models.EngineBDS,
		Path:   bdsDir,
	})
	if err != nil {
		t.Fatalf("OptimizeLowLagProperties(BDS) failed: %v", err)
	}
	if bdsProps["view-distance"] != "10" || bdsProps["tick-distance"] != "4" {
		t.Fatalf("expected optimized bedrock properties, got %+v", bdsProps)
	}

	// Verify Turkish/EU decimal comma TPS parsing
	m := &Manager{
		consoles: make(map[string]*consoleState),
	}
	m.processLineEvents("srv-test", "[21:44:30] [Server thread/INFO]: TPS from last 1m, 5m, 15m: 19,9, 20,0, 19,9")
	cs := m.getConsole("srv-test")
	if cs.tps != 19.9 {
		t.Fatalf("expected TPS 19.9 from comma decimal log, got %v", cs.tps)
	}

	// Verify low-RAM Aikar args omit AlwaysPreTouch and use 4M regions
	lowArgs := strings.Join(buildJVMArgs(2048, models.JVMAikar, 25, models.EnginePaper), " ")
	if strings.Contains(lowArgs, "AlwaysPreTouch") {
		t.Fatalf("expected AlwaysPreTouch omitted for 2048MB heap, got %s", lowArgs)
	}
	if !strings.Contains(lowArgs, "G1HeapRegionSize=4M") || !strings.Contains(lowArgs, "MaxGCPauseMillis=100") {
		t.Fatalf("expected tuned low-RAM G1 flags, got %s", lowArgs)
	}
}

func TestBuildLivePropertyCommands(t *testing.T) {
	prev := map[string]string{
		"gamemode":   "survival",
		"difficulty": "normal",
		"white-list": "false",
		"pvp":        "true",
	}
	next := map[string]string{
		"gamemode":   "creative",
		"difficulty": "hard",
		"white-list": "true",
		"pvp":        "false",
	}

	cmds, applied := buildLivePropertyCommands(models.EnginePaper, prev, next)
	wantCmds := []string{"defaultgamemode creative", "gamemode creative @a", "difficulty hard", "whitelist on"}
	if len(cmds) != len(wantCmds) {
		t.Fatalf("unexpected Java live cmds %v, want %v", cmds, wantCmds)
	}
	for i := range wantCmds {
		if cmds[i] != wantCmds[i] {
			t.Fatalf("cmd[%d] = %q, want %q", i, cmds[i], wantCmds[i])
		}
	}
	if len(applied) != 3 {
		t.Fatalf("expected 3 Java applied keys, got %v", applied)
	}

	bdsCmds, bdsApplied := buildLivePropertyCommands(models.EngineBDS, prev, next)
	wantBDS := []string{"defaultgamemode creative", "gamemode creative @a", "difficulty hard", "allowlist reload", "gamerule pvp false"}
	if len(bdsCmds) != len(wantBDS) || len(bdsApplied) != 4 {
		t.Fatalf("unexpected BDS live cmds=%v applied=%v", bdsCmds, bdsApplied)
	}

	noCmds, noApplied := buildLivePropertyCommands(models.EnginePaper, prev, prev)
	if len(noCmds) != 0 || len(noApplied) != 0 {
		t.Fatalf("expected no-op for unchanged properties, got cmds=%v applied=%v", noCmds, noApplied)
	}
}

func TestExtractCrashSummaryFabric(t *testing.T) {
	cs := newConsoleState()
	lines := []struct{ lvl, txt string }{
		{"INFO", "[00:03:22] [main/INFO]: Loading Minecraft 26.2 with Fabric Loader 0.20.1"},
		{"ERROR", "[00:03:23] [main/ERROR]: Incompatible mods found!"},
		{"ERROR", "net.fabricmc.loader.impl.FormattedException: Some of your mods are incompatible with the game or each other!"},
		{"INFO", "\t - Mod 'Vein Miner' (mr_vein_miner) 26.x requires any version of fabric-resource-loader-v0, which is missing!"},
		{"INFO", "\tat net.fabricmc.loader.impl.FormattedException.ofLocalized(FormattedException.java:51)"},
		{"INFO", "\tat net.fabricmc.loader.impl.FabricLoaderImpl.load(FabricLoaderImpl.java:207)"},
		{"INFO", "\tat net.fabricmc.loader.impl.launch.knot.Knot.init(Knot.java:142)"},
	}
	for _, l := range lines {
		cs.lines = append(cs.lines, models.ConsoleLine{Level: l.lvl, Text: l.txt})
	}
	got := extractCrashSummary(cs)
	if !strings.Contains(got, "requires any version of fabric-resource-loader-v0") {
		t.Fatalf("expected Fabric missing dependency line, got %q", got)
	}
}

func TestSyncCustomSkinsAcrossEngines(t *testing.T) {
	// 1. BDS toggles disable-custom-skins
	bdsDir := t.TempDir()
	bdsInst := models.ServerInstance{ID: "b1", Engine: models.EngineBDS, Path: bdsDir}
	if err := SyncCustomSkins(bdsInst); err != nil {
		t.Fatalf("SyncCustomSkins(BDS default) failed: %v", err)
	}
	props, _ := ReadProperties(bdsDir)
	if props["disable-custom-skins"] != "false" {
		t.Fatalf("expected disable-custom-skins=false by default, got %q", props["disable-custom-skins"])
	}
	disabled := false
	bdsInst.AllowCustomSkins = &disabled
	if err := SyncCustomSkins(bdsInst); err != nil {
		t.Fatalf("SyncCustomSkins(BDS disabled) failed: %v", err)
	}
	props, _ = ReadProperties(bdsDir)
	if props["disable-custom-skins"] != "true" {
		t.Fatalf("expected disable-custom-skins=true when disabled, got %q", props["disable-custom-skins"])
	}

	// 2. PowerNukkitX toggles force-skin-trusted in pnx.yml
	pnxDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(pnxDir, "pnx.yml"), []byte("settings:\n  force-skin-trusted: true\n"), 0o644)
	pnxInst := models.ServerInstance{ID: "pnx1", Engine: models.EnginePowerNukkitX, Path: pnxDir}
	if err := SyncCustomSkins(pnxInst); err != nil {
		t.Fatalf("SyncCustomSkins(PNX) failed: %v", err)
	}
	rawPnx, _ := os.ReadFile(filepath.Join(pnxDir, "pnx.yml"))
	if !strings.Contains(string(rawPnx), "force-skin-trusted: false") {
		t.Fatalf("expected force-skin-trusted: false in pnx.yml, got:\n%s", string(rawPnx))
	}

	// 3. Modern Geyser v12 config updates enable-custom-content in place without appending removed v1 keys,
	//    and syncs SkinsRestorer config on both Paper (plugins/) and Fabric (config/skinsrestorer/).
	paperDir := t.TempDir()
	geyserDir := filepath.Join(paperDir, "plugins", "Geyser-Spigot")
	_ = os.MkdirAll(geyserDir, 0o755)
	_ = os.WriteFile(filepath.Join(geyserDir, "config.yml"), []byte("gameplay:\n  enable-custom-content: false\nconfig-version: 12\n"), 0o644)
	srDir := filepath.Join(paperDir, "plugins", "SkinsRestorer")
	_ = os.MkdirAll(srDir, 0o755)
	_ = os.WriteFile(filepath.Join(srDir, "config.yml"), []byte("server:\n    sound:\n        enabled: true\nlogin:\n    offlineModeWarning:\n        enabled: true\nadvanced:\n    disableOnJoinSkins: true\n    enablePaperJoinListener: false\n"), 0o644)
	paperInst := models.ServerInstance{
		ID:        "p1",
		Engine:    models.EnginePaper,
		Path:      paperDir,
		CrossPlay: models.CrossPlayConfig{Enabled: true, Floodgate: true},
	}
	if err := SyncCustomSkins(paperInst); err != nil {
		t.Fatalf("SyncCustomSkins(Paper/Geyser) failed: %v", err)
	}
	rawGeyser, _ := os.ReadFile(filepath.Join(geyserDir, "config.yml"))
	gStr := string(rawGeyser)
	if !strings.Contains(gStr, "  enable-custom-content: true") {
		t.Fatalf("expected Geyser custom content enabled in place, got:\n%s", gStr)
	}
	if strings.Contains(gStr, "allow-third-party-capes") {
		t.Fatalf("expected deprecated Geyser v1 key NOT appended to v12 config, got:\n%s", gStr)
	}
	rawSR, _ := os.ReadFile(filepath.Join(srDir, "config.yml"))
	srStr := string(rawSR)
	if !strings.Contains(srStr, "enablePaperJoinListener: true") ||
		!strings.Contains(srStr, "disableOnJoinSkins: false") ||
		strings.Contains(srStr, "enabled: true") {
		t.Fatalf("expected SkinsRestorer join listener, no-warning, and muted refresh sound, got:\n%s", srStr)
	}

	fabricDir := t.TempDir()
	fabricSRDir := filepath.Join(fabricDir, "config", "skinsrestorer")
	_ = os.MkdirAll(fabricSRDir, 0o755)
	_ = os.WriteFile(filepath.Join(fabricSRDir, "config.yml"), []byte("login:\n    offlineModeWarning:\n        enabled: true\nadvanced:\n    disableOnJoinSkins: true\n"), 0o644)
	fabricInst := models.ServerInstance{ID: "f1", Engine: models.EngineFabric, Path: fabricDir}
	if err := SyncCustomSkins(fabricInst); err != nil {
		t.Fatalf("SyncCustomSkins(Fabric) failed: %v", err)
	}
	rawFabricSR, _ := os.ReadFile(filepath.Join(fabricSRDir, "config.yml"))
	if !strings.Contains(string(rawFabricSR), "disableOnJoinSkins: false") || strings.Contains(string(rawFabricSR), "enabled: true") {
		t.Fatalf("expected Fabric SkinsRestorer config synced, got:\n%s", string(rawFabricSR))
	}
}

func TestApplyInitialServerPropertiesWithSeed(t *testing.T) {
	// Java engine writes eula.txt, port, motd, level-name, and level-seed
	javaDir := t.TempDir()
	javaInst := models.ServerInstance{
		ID:           "java-seed",
		Name:         "Sakura SMP",
		Engine:       models.EnginePaper,
		JavaPort:     25566,
		ActiveWorld:  "cherry_world",
		WorldSeed:    "4167799982467607063",
		EULAAccepted: true,
		Path:         javaDir,
	}
	if err := ApplyInitialServerProperties(javaInst); err != nil {
		t.Fatalf("ApplyInitialServerProperties(Java) failed: %v", err)
	}
	jProps, err := ReadProperties(javaDir)
	if err != nil {
		t.Fatal(err)
	}
	if jProps["level-seed"] != "4167799982467607063" || jProps["server-port"] != "25566" || jProps["level-name"] != "cherry_world" {
		t.Fatalf("unexpected Java initial properties: %+v", jProps)
	}

	// BDS with pre-existing extracted server.properties must still receive custom port, name, and level-seed
	bdsDir := t.TempDir()
	_ = WriteProperties(bdsDir, map[string]string{
		"server-name": "Dedicated Server",
		"server-port": "19132",
		"level-name":  "Bedrock level",
		"level-seed":  "",
	})
	bdsInst := models.ServerInstance{
		ID:          "bds-seed",
		Name:        "Pale Bedrock",
		Engine:      models.EngineBDS,
		BedrockPort: 19134,
		ActiveWorld: "Bedrock level",
		WorldSeed:   "8827588103992507105",
		Path:        bdsDir,
	}
	if err := ApplyInitialServerProperties(bdsInst); err != nil {
		t.Fatalf("ApplyInitialServerProperties(BDS) failed: %v", err)
	}
	bProps, err := ReadProperties(bdsDir)
	if err != nil {
		t.Fatal(err)
	}
	if bProps["level-seed"] != "8827588103992507105" || bProps["server-port"] != "19134" || bProps["server-name"] != "Pale Bedrock" {
		t.Fatalf("unexpected BDS initial properties: %+v", bProps)
	}

	// PowerNukkitX without pre-existing properties creates defaults with level-seed
	pnxDir := t.TempDir()
	pnxInst := models.ServerInstance{
		ID:          "pnx-seed",
		Name:        "PNX Cherry",
		Engine:      models.EnginePowerNukkitX,
		BedrockPort: 19135,
		ActiveWorld: "world",
		WorldSeed:   "-5873675906827342716",
		Path:        pnxDir,
	}
	if err := ApplyInitialServerProperties(pnxInst); err != nil {
		t.Fatalf("ApplyInitialServerProperties(PNX) failed: %v", err)
	}
	pProps, err := ReadProperties(pnxDir)
	if err != nil {
		t.Fatal(err)
	}
	if pProps["level-seed"] != "-5873675906827342716" || pProps["server-port"] != "19135" {
		t.Fatalf("unexpected PNX initial properties: %+v", pProps)
	}
}

func TestSyncGeyserTransport(t *testing.T) {
	srvDir := t.TempDir()
	geyserCfgPath := filepath.Join(srvDir, "plugins", "Geyser-Spigot", "config.yml")
	if err := os.MkdirAll(filepath.Dir(geyserCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	v12Cfg := `config-version: 12
bedrock:
  address: 0.0.0.0
  port: 19132
  webrtc-port: 0
  transport: nethernet
  clone-remote-port: false
java:
  address: 127.0.0.1
  port: 25565
  auth-type: online
`
	if err := os.WriteFile(geyserCfgPath, []byte(v12Cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	inst := models.ServerInstance{
		ID:       "srv-geyser-v12",
		Engine:   models.EnginePaper,
		JavaPort: 25565,
		Path:     srvDir,
		CrossPlay: models.CrossPlayConfig{
			Enabled:     true,
			BedrockPort: 19132,
			Floodgate:   true,
		},
	}
	if err := SyncServerSettings(inst); err != nil {
		t.Fatalf("SyncServerSettings failed: %v", err)
	}

	raw, err := os.ReadFile(geyserCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := string(raw)
	if !strings.Contains(updated, "transport: both") {
		t.Fatalf("expected transport: both in Geyser config, got:\n%s", updated)
	}
	if !strings.Contains(updated, "webrtc-port: 19133") {
		t.Fatalf("expected webrtc-port: 19133 in Geyser config, got:\n%s", updated)
	}
	if !strings.Contains(updated, "auth-type: floodgate") {
		t.Fatalf("expected auth-type: floodgate in Geyser config, got:\n%s", updated)
	}
}

func TestSyncGeyserMTU(t *testing.T) {
	srvDir := t.TempDir()
	cfgPath := filepath.Join(srvDir, "plugins", "Geyser-Spigot", "config.yml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	inst := models.ServerInstance{
		ID:       "srv-geyser-mtu",
		Engine:   models.EnginePaper,
		JavaPort: 25565,
		Path:     srvDir,
		CrossPlay: models.CrossPlayConfig{
			Enabled:     true,
			BedrockPort: 19132,
			Floodgate:   true,
		},
	}

	// 1. Geyser v12 config with unconfigured upstream default mtu: 1400 -> lowered to 1200 in-place.
	v12Default := `config-version: 12
bedrock:
  port: 19132
  webrtc-port: 19133
  transport: both
advanced:
  bedrock:
    mtu: 1400
`
	if err := os.WriteFile(cfgPath, []byte(v12Default), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SyncGeyserTransport(inst); err != nil {
		t.Fatalf("SyncGeyserTransport failed: %v", err)
	}
	got, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(got), "    mtu: 1200") {
		t.Fatalf("expected nested v12 mtu lowered to 1200, got:\n%s", string(got))
	}

	// 2. Legacy config with commented `# mtu: 1400` -> uncommented as `mtu: 1200`.
	legacyCommented := `bedrock:
  port: 19132
  transport: both
# mtu: 1400
`
	if err := os.WriteFile(cfgPath, []byte(legacyCommented), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SyncGeyserTransport(inst); err != nil {
		t.Fatalf("SyncGeyserTransport failed: %v", err)
	}
	got, _ = os.ReadFile(cfgPath)
	if !strings.Contains(string(got), "\nmtu: 1200\n") {
		t.Fatalf("expected commented mtu uncommented to mtu: 1200, got:\n%s", string(got))
	}

	// 3. Legacy config missing mtu -> appends top-level mtu: 1200.
	legacyMissing := `bedrock:
  port: 19132
  transport: both
`
	if err := os.WriteFile(cfgPath, []byte(legacyMissing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SyncGeyserTransport(inst); err != nil {
		t.Fatalf("SyncGeyserTransport failed: %v", err)
	}
	got, _ = os.ReadFile(cfgPath)
	if !strings.Contains(string(got), "\nmtu: 1200\n") {
		t.Fatalf("expected mtu: 1200 appended to legacy config, got:\n%s", string(got))
	}

	// 4. User-customized mtu values (1100, 1350) must be preserved untouched.
	for _, customMTU := range []string{"1100", "1350"} {
		customCfg := fmt.Sprintf("config-version: 12\nbedrock:\n  port: 19132\nadvanced:\n  bedrock:\n    mtu: %s\n", customMTU)
		if err := os.WriteFile(cfgPath, []byte(customCfg), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := SyncGeyserTransport(inst); err != nil {
			t.Fatalf("SyncGeyserTransport failed: %v", err)
		}
		got, _ = os.ReadFile(cfgPath)
		if !strings.Contains(string(got), "    mtu: "+customMTU) {
			t.Fatalf("expected custom mtu %s preserved, got:\n%s", customMTU, string(got))
		}
	}
}
