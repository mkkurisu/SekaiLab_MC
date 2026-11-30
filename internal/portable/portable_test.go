package portable

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
	"github.com/mkkurisu/sekailab-mc/internal/worlds"
)

func waitForJobDone(t *testing.T, pm *Manager, jobID string) JobStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, ok := pm.GetJob(jobID)
		if !ok {
			t.Fatalf("job %s disappeared", jobID)
		}
		if j.Done {
			return j
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s", jobID)
	return JobStatus{}
}

func TestSLSFExportExcludesSecretsAndBinariesAndImportsWithBDSAdaptation(t *testing.T) {
	archDir := filepath.Join(t.TempDir(), "Archive")
	t.Setenv("SEKAILAB_SYSTEM_LANG", "tr")
	t.Setenv("SEKAILAB_ARCHIVE_DIR", archDir)

	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	srvDir := filepath.Join(st.ServersDir(), "src-srv")
	for _, d := range []string{
		filepath.Join(srvDir, "worlds", "Bedrock level"),
		filepath.Join(srvDir, "resource_packs", "tensura"),
		filepath.Join(srvDir, "worldlines", "snapshots"),
		filepath.Join(srvDir, "cache"),
		filepath.Join(srvDir, "plugins", "playit-gg"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	_ = os.WriteFile(filepath.Join(srvDir, "server.properties"), []byte("server-name=TestBDS\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "worlds", "Bedrock level", "level.dat"), []byte("LEVELDAT"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "resource_packs", "tensura", "manifest.json"), []byte(`{"format_version":2}`), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "worldlines", "worldlines.json"), []byte(`{"nodes":[]}`), 0o644)
	// Secrets & caches & core binary must be excluded
	_ = os.WriteFile(filepath.Join(srvDir, "playit.toml"), []byte("secret=abc"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "plugins", "playit-gg", "agent.secret"), []byte("xyz"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "cache", "patched.jar"), []byte("heavy"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "bedrock_server.exe"), []byte("exe"), 0o644)

	inst := models.ServerInstance{
		ID:          "src-srv",
		Name:        "Kiraz SMP",
		Engine:      models.EngineBDS,
		MCVersion:   "1.21.50",
		BedrockPort: 19132,
		JavaPort:    25565,
		ActiveWorld: "Bedrock level",
		Path:        srvDir,
	}
	_ = st.SaveInstance(inst)

	pm := NewManager(st)
	job, err := pm.StartExport(inst, PackageSLSF, "")
	if err != nil {
		t.Fatalf("StartExport failed: %v", err)
	}
	done := waitForJobDone(t, pm, job.ID)
	if done.Error != "" || done.Percent != 100 {
		t.Fatalf("export job failed: %+v", done)
	}
	if !strings.HasPrefix(done.Filename, "sunucu_") || !strings.HasSuffix(done.Filename, ".slsf") {
		t.Fatalf("expected TR-prefixed .slsf filename, got %q", done.Filename)
	}

	zr, err := zip.OpenReader(done.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, f := range zr.File {
		seen[f.Name] = true
		if strings.Contains(f.Name, "playit") || strings.Contains(f.Name, "cache/") || strings.HasSuffix(f.Name, "bedrock_server.exe") {
			t.Fatalf("secret/cache/binary leaked into .slsf: %s", f.Name)
		}
	}
	_ = zr.Close()
	for _, want := range []string{
		ManifestFilename,
		"server_files/server.properties",
		"server_files/worlds/Bedrock level/level.dat",
		"server_files/resource_packs/tensura/manifest.json",
		"server_files/worldlines/worldlines.json",
	} {
		if !seen[want] {
			t.Fatalf("expected %s inside exported .slsf archive", want)
		}
	}

	// Copy .slsf to temp file because StartImportFromTempFile always deletes its input temp file
	tmpCopy := filepath.Join(t.TempDir(), "upload.slsf")
	rawZip, err := os.ReadFile(done.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(tmpCopy, rawZip, 0o644)

	impJob, err := pm.StartImportFromTempFile(tmpCopy, done.Filename, "", "Mobil Kiraz", "auto", "android")
	if err != nil {
		t.Fatal(err)
	}
	impDone := waitForJobDone(t, pm, impJob.ID)
	if impDone.Error != "" || impDone.Percent != 100 {
		t.Fatalf("import job failed: %+v", impDone)
	}
	if impDone.EngineAdaptedFrom != "bds" || impDone.EngineAdaptedTo != "powernukkitx" || len(impDone.Warnings) == 0 {
		t.Fatalf("expected automatic BDS->PowerNukkitX Android adaptation, got %+v", impDone)
	}
	importedInst, err := st.GetInstance(impDone.ServerID)
	if err != nil || importedInst.Engine != models.EnginePowerNukkitX || importedInst.Name != "Mobil Kiraz" {
		t.Fatalf("unexpected imported instance: %+v err=%v", importedInst, err)
	}
	if _, err := os.Stat(filepath.Join(importedInst.Path, "worlds", "Bedrock level", "level.dat")); err != nil {
		t.Fatalf("expected imported world preserved: %v", err)
	}
}

func TestSLWPAndSLTPRoundTripAndZipSlipGuard(t *testing.T) {
	archDir := filepath.Join(t.TempDir(), "ArchiveEN")
	t.Setenv("SEKAILAB_SYSTEM_LANG", "en")
	t.Setenv("SEKAILAB_ARCHIVE_DIR", archDir)

	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(st.ServersDir(), "java-src")
	for _, d := range []string{
		filepath.Join(srcDir, "world", "region"),
		filepath.Join(srcDir, "world_nether", "DIM-1"),
		filepath.Join(srcDir, "plugins", "SkinsRestorer", "skins"),
		filepath.Join(srcDir, "mods"),
		filepath.Join(srcDir, "config"),
	} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(srcDir, "world", "level.dat"), []byte("OVERWORLD"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world", "region", "r.0.0.mca"), []byte("MCA"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world_nether", "DIM-1", "level.dat"), []byte("NETHER"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "plugins", "SkinsRestorer", "skins", "tensura.customskin"), []byte("SKIN"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "plugins", "SekaiLabChatHints.jar"), []byte("HINTJAR"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "mods", "lithium.jar"), []byte("MOD"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "config", "paper.yml"), []byte("CFG"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "sekailab_skin_assignments.json"), []byte(`{"kurisu":{"skinName":"tensura"}}`), 0o644)

	srcInst := models.ServerInstance{
		ID:          "java-src",
		Name:        "Java Source",
		Engine:      models.EnginePaper,
		ActiveWorld: "world",
		Path:        srcDir,
	}
	dstDir := filepath.Join(st.ServersDir(), "java-dst")
	_ = os.MkdirAll(dstDir, 0o755)
	_ = os.WriteFile(filepath.Join(dstDir, "server.properties"), []byte("motd=KeepMe\n"), 0o644)
	dstInst := models.ServerInstance{
		ID:          "java-dst",
		Name:        "Java Dest",
		Engine:      models.EnginePaper,
		ActiveWorld: "world",
		Path:        dstDir,
	}
	_ = st.SaveInstance(srcInst)
	_ = st.SaveInstance(dstInst)

	pm := NewManager(st)

	// Export + Import .slwp world pack
	wJob, err := pm.StartExport(srcInst, PackageSLWP, "world")
	if err != nil {
		t.Fatal(err)
	}
	wDone := waitForJobDone(t, pm, wJob.ID)
	if wDone.Error != "" || !strings.HasPrefix(wDone.Filename, "world_") {
		t.Fatalf("unexpected SLWP export result: %+v", wDone)
	}
	wTmp := filepath.Join(t.TempDir(), "in.slwp")
	b, _ := os.ReadFile(wDone.OutputPath)
	_ = os.WriteFile(wTmp, b, 0o644)
	wImpJob, err := pm.StartImportFromTempFile(wTmp, wDone.Filename, dstInst.ID, "imported_realm", "", "")
	if err != nil {
		t.Fatal(err)
	}
	wImpDone := waitForJobDone(t, pm, wImpJob.ID)
	if wImpDone.Error != "" {
		t.Fatalf("SLWP import failed: %+v", wImpDone)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "imported_realm", "region", "r.0.0.mca")); err != nil {
		t.Fatalf("expected SLWP overworld region extracted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "imported_realm_nether", "DIM-1", "level.dat")); err != nil {
		t.Fatalf("expected SLWP nether dimension extracted: %v", err)
	}

	// Export + Import .sltp template pack (excludes worlds & server.properties & ChatHints JAR)
	tJob, err := pm.StartExport(srcInst, PackageSLTP, "")
	if err != nil {
		t.Fatal(err)
	}
	tDone := waitForJobDone(t, pm, tJob.ID)
	if tDone.Error != "" || !strings.HasPrefix(tDone.Filename, "template_") {
		t.Fatalf("unexpected SLTP export result: %+v", tDone)
	}
	tTmp := filepath.Join(t.TempDir(), "in.sltp")
	tb, _ := os.ReadFile(tDone.OutputPath)
	_ = os.WriteFile(tTmp, tb, 0o644)
	tImpJob, err := pm.StartImportFromTempFile(tTmp, tDone.Filename, dstInst.ID, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	tImpDone := waitForJobDone(t, pm, tImpJob.ID)
	if tImpDone.Error != "" {
		t.Fatalf("SLTP import failed: %+v", tImpDone)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "mods", "lithium.jar")); err != nil {
		t.Fatalf("expected template mod extracted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "plugins", "SekaiLabChatHints.jar")); !os.IsNotExist(err) {
		t.Fatal("SekaiLabChatHints.jar should not be bundled in .sltp")
	}
	propsAfter, _ := os.ReadFile(filepath.Join(dstDir, "server.properties"))
	if string(propsAfter) != "motd=KeepMe\n" {
		t.Fatalf("expected existing server.properties untouched, got %q", string(propsAfter))
	}

	// Zip-slip guard test
	evilPath := filepath.Join(t.TempDir(), "evil.sltp")
	f, _ := os.Create(evilPath)
	zw := zip.NewWriter(f)
	mw, _ := zw.Create(ManifestFilename)
	_, _ = mw.Write([]byte(`{"formatVersion":1,"packageType":"sltp"}`))
	ew, _ := zw.Create("template_files/../../outside.txt")
	_, _ = ew.Write([]byte("pwn"))
	_ = zw.Close()
	_ = f.Close()

	evilJob, err := pm.StartImportFromTempFile(evilPath, "evil.sltp", dstInst.ID, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	evilDone := waitForJobDone(t, pm, evilJob.ID)
	if !strings.Contains(evilDone.Error, "zip-slip") {
		t.Fatalf("expected zip-slip rejection, got: %+v", evilDone)
	}
}

func makeTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 16, G: 185, B: 129, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readFileMust(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("failed reading %s: %v", p, err)
	}
	return string(b)
}

func TestSLSFWorldlineGraphRoundTripAndSwitch(t *testing.T) {
	archDir := filepath.Join(t.TempDir(), "ArchiveSLSF")
	t.Setenv("SEKAILAB_SYSTEM_LANG", "tr")
	t.Setenv("SEKAILAB_ARCHIVE_DIR", archDir)

	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	srvDir := filepath.Join(st.ServersDir(), "src-wl-slsf")
	for _, d := range []string{
		filepath.Join(srvDir, "world", "region"),
		filepath.Join(srvDir, "world_nether", "DIM-1"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(srvDir, "server.properties"), []byte("level-name=world\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "world", "level.dat"), []byte("OVERWORLD_V1"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "world", "region", "r.0.0.mca"), []byte("MCA_V1"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "world_nether", "DIM-1", "level.dat"), []byte("NETHER_V1"), 0o644)

	srcInst := models.ServerInstance{
		ID:          "src-wl-slsf",
		Name:        "Graph SLSF Src",
		Engine:      models.EnginePaper,
		MCVersion:   "1.21.4",
		JavaPort:    25565,
		BedrockPort: 19132,
		ActiveWorld: "world",
		Path:        srvDir,
	}
	if err := st.SaveInstance(srcInst); err != nil {
		t.Fatal(err)
	}

	if _, err := worlds.LoadWorldlineGraph(srcInst); err != nil {
		t.Fatal(err)
	}
	if _, err := worlds.SaveWorldlineCustomThumbnail(srcInst, "wl-root", makeTestPNGBytes(t)); err != nil {
		t.Fatal(err)
	}
	_, branchNode, err := worlds.CreateWorldlineBranch(srcInst, worlds.CreateWorldlineOpts{
		Name:        "Ejderha Oncesi",
		AccentColor: "violet",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Mutate active world after branching so wl-root holds V1 snapshot while active branch holds V2 live
	_ = os.WriteFile(filepath.Join(srvDir, "world", "level.dat"), []byte("OVERWORLD_V2"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "world_nether", "DIM-1", "level.dat"), []byte("NETHER_V2"), 0o644)

	pm := NewManager(st)
	expJob, err := pm.StartExport(srcInst, PackageSLSF, "")
	if err != nil {
		t.Fatal(err)
	}
	expDone := waitForJobDone(t, pm, expJob.ID)
	if expDone.Error != "" {
		t.Fatalf("SLSF export failed: %+v", expDone)
	}

	tmpSLSF := filepath.Join(t.TempDir(), "in.slsf")
	rawSLSF, err := os.ReadFile(expDone.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(tmpSLSF, rawSLSF, 0o644)

	impJob, err := pm.StartImportFromTempFile(tmpSLSF, expDone.Filename, "", "Imported Graph Server", "", "windows")
	if err != nil {
		t.Fatal(err)
	}
	impDone := waitForJobDone(t, pm, impJob.ID)
	if impDone.Error != "" {
		t.Fatalf("SLSF import failed: %+v", impDone)
	}

	importedInst, err := st.GetInstance(impDone.ServerID)
	if err != nil {
		t.Fatal(err)
	}
	if importedInst.ID == srcInst.ID {
		t.Fatalf("expected new server ID on import, got %s", importedInst.ID)
	}

	impGraph, err := worlds.LoadWorldlineGraph(importedInst)
	if err != nil {
		t.Fatal(err)
	}
	if impGraph.ServerID != importedInst.ID {
		t.Fatalf("expected imported graph.ServerID=%s, got %s", importedInst.ID, impGraph.ServerID)
	}
	if len(impGraph.Nodes) != 2 || impGraph.ActiveNodeID != branchNode.ID {
		t.Fatalf("unexpected imported SLSF graph: %+v", impGraph)
	}
	for _, n := range impGraph.Nodes {
		if n.ID == "wl-root" {
			if !n.HasThumbnail || n.ThumbnailFile == "" {
				t.Fatalf("expected root thumbnail preserved on SLSF import: %+v", n)
			}
			if _, err := os.Stat(filepath.Join(importedInst.Path, "worldlines", "thumbs", filepath.Base(n.ThumbnailFile))); err != nil {
				t.Fatalf("expected thumbnail file on disk: %v", err)
			}
		}
	}

	if _, err := worlds.SwitchWorldline(importedInst, "wl-root", true); err != nil {
		t.Fatalf("SwitchWorldline on imported SLSF server failed: %v", err)
	}
	if got := readFileMust(t, filepath.Join(importedInst.Path, "world", "level.dat")); got != "OVERWORLD_V1" {
		t.Fatalf("expected rolled-back OVERWORLD_V1, got %q", got)
	}
	if got := readFileMust(t, filepath.Join(importedInst.Path, "world_nether", "DIM-1", "level.dat")); got != "NETHER_V1" {
		t.Fatalf("expected rolled-back NETHER_V1, got %q", got)
	}
}

func TestSLWPLineGraphExportAternosLayoutAndImportRoundTrip(t *testing.T) {
	archDir := filepath.Join(t.TempDir(), "ArchiveSLWP")
	t.Setenv("SEKAILAB_SYSTEM_LANG", "tr")
	t.Setenv("SEKAILAB_ARCHIVE_DIR", archDir)

	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(st.ServersDir(), "paper-src-wl")
	for _, d := range []string{
		filepath.Join(srcDir, "world", "region"),
		filepath.Join(srcDir, "world_nether", "DIM-1", "region"),
		filepath.Join(srcDir, "world_the_end", "DIM1", "region"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(srcDir, "server.properties"), []byte("level-name=world\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world", "level.dat"), []byte("BEFORE_DRAGON"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world", "region", "r.0.0.mca"), []byte("OVERWORLD_REGION_V1"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world_nether", "DIM-1", "region", "r.0.0.mca"), []byte("NETHER_V1"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world_nether", "uid.dat"), []byte("NETHER_UID"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world_the_end", "DIM1", "region", "r.0.0.mca"), []byte("END_V1"), 0o644)

	srcInst := models.ServerInstance{
		ID:          "paper-src-wl",
		Name:        "Paper Source",
		Engine:      models.EnginePaper,
		ActiveWorld: "world",
		Path:        srcDir,
	}
	_ = st.SaveInstance(srcInst)

	if _, err := worlds.LoadWorldlineGraph(srcInst); err != nil {
		t.Fatal(err)
	}
	if _, err := worlds.SaveWorldlineCustomThumbnail(srcInst, "wl-root", makeTestPNGBytes(t)); err != nil {
		t.Fatal(err)
	}
	_, branchNode, err := worlds.CreateWorldlineBranch(srcInst, worlds.CreateWorldlineOpts{
		Name:        "Ejderha Öncesi",
		Note:        "Boss öncesi yedek",
		AccentColor: "amber",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Mutate live world for active branch so exported active folder reflects live world state
	_ = os.WriteFile(filepath.Join(srcDir, "world", "level.dat"), []byte("AFTER_DRAGON"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world_nether", "DIM-1", "region", "r.0.0.mca"), []byte("NETHER_V2"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "world_the_end", "DIM1", "region", "r.0.0.mca"), []byte("END_V2"), 0o644)

	pm := NewManager(st)
	expJob, err := pm.StartExport(srcInst, PackageSLWP, "world")
	if err != nil {
		t.Fatal(err)
	}
	expDone := waitForJobDone(t, pm, expJob.ID)
	if expDone.Error != "" {
		t.Fatalf("SLWP export failed: %+v", expDone)
	}

	// Inspect raw .slwp zip entries for Aternos / Vanilla compatibility + Line-Graph metadata
	zr, err := zip.OpenReader(expDone.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	zipEntries := make(map[string]string)
	for _, f := range zr.File {
		if strings.Contains(f.Name, "__sekailab_") {
			_ = zr.Close()
			t.Fatalf("unexpected proprietary __sekailab_ path inside .slwp branch folders: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		rc, oErr := f.Open()
		if oErr != nil {
			_ = zr.Close()
			t.Fatal(oErr)
		}
		var b bytes.Buffer
		_, _ = b.ReadFrom(rc)
		_ = rc.Close()
		zipEntries[f.Name] = b.String()
	}
	_ = zr.Close()

	var manifest PackageManifest
	if err := json.Unmarshal([]byte(zipEntries[ManifestFilename]), &manifest); err != nil {
		t.Fatal(err)
	}
	if !manifest.HasWorldlines ||
		manifest.WorldlineFolders["wl-root"] != "Alpha-Prime" ||
		manifest.WorldlineFolders[branchNode.ID] != "Ejderha-Oncesi" {
		t.Fatalf("unexpected manifest worldline metadata: %+v", manifest)
	}
	if _, ok := zipEntries["worldlines/graph.json"]; !ok {
		t.Fatal("missing worldlines/graph.json in .slwp")
	}
	if _, ok := zipEntries["worldlines/thumbs/wl-root.png"]; !ok {
		t.Fatal("missing thumbnail worldlines/thumbs/wl-root.png in .slwp")
	}

	for path, want := range map[string]string{
		"Alpha-Prime/level.dat":               "BEFORE_DRAGON",
		"Alpha-Prime/DIM-1/region/r.0.0.mca":  "NETHER_V1",
		"Alpha-Prime/DIM1/region/r.0.0.mca":   "END_V1",
		"Ejderha-Oncesi/level.dat":            "AFTER_DRAGON",
		"Ejderha-Oncesi/DIM-1/region/r.0.0.mca": "NETHER_V2",
		"Ejderha-Oncesi/DIM1/region/r.0.0.mca":  "END_V2",
	} {
		if got := zipEntries[path]; got != want {
			t.Fatalf("zip entry %s = %q, want %q", path, got, want)
		}
	}

	slwpRaw, err := os.ReadFile(expDone.OutputPath)
	if err != nil {
		t.Fatal(err)
	}

	// Subtest A: Fresh Paper target
	t.Run("FreshPaperTarget", func(t *testing.T) {
		freshDir := filepath.Join(st.ServersDir(), "paper-fresh")
		_ = os.MkdirAll(freshDir, 0o755)
		_ = os.WriteFile(filepath.Join(freshDir, "server.properties"), []byte("level-name=world\nmotd=Fresh\n"), 0o644)
		freshInst := models.ServerInstance{
			ID:          "paper-fresh",
			Name:        "Paper Fresh",
			Engine:      models.EnginePaper,
			ActiveWorld: "world",
			Path:        freshDir,
		}
		_ = st.SaveInstance(freshInst)

		tmpIn := filepath.Join(t.TempDir(), "fresh.slwp")
		_ = os.WriteFile(tmpIn, slwpRaw, 0o644)
		impJob, err := pm.StartImportFromTempFile(tmpIn, expDone.Filename, freshInst.ID, "slwp_world", "", "")
		if err != nil {
			t.Fatal(err)
		}
		impDone := waitForJobDone(t, pm, impJob.ID)
		if impDone.Error != "" {
			t.Fatalf("fresh Paper SLWP import failed: %+v", impDone)
		}

		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world", "level.dat")); got != "AFTER_DRAGON" {
			t.Fatalf("expected active overworld AFTER_DRAGON, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world_nether", "DIM-1", "region", "r.0.0.mca")); got != "NETHER_V2" {
			t.Fatalf("expected active nether NETHER_V2, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world_nether", "uid.dat")); got != "NETHER_UID" {
			t.Fatalf("expected nether uid.dat preserved, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world_the_end", "DIM1", "region", "r.0.0.mca")); got != "END_V2" {
			t.Fatalf("expected active end END_V2, got %q", got)
		}

		props, pErr := engine.ReadProperties(freshDir)
		if pErr != nil || props["level-name"] != "slwp_world" {
			t.Fatalf("expected server.properties level-name=slwp_world, got %+v err=%v", props, pErr)
		}

		g, err := worlds.LoadWorldlineGraph(freshInst)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Nodes) != 2 || g.ActiveNodeID != branchNode.ID {
			t.Fatalf("expected 2 nodes and active %s, got %+v", branchNode.ID, g)
		}
		for _, n := range g.Nodes {
			if n.ID == branchNode.ID && (n.Note != "Boss öncesi yedek" || n.AccentColor != "amber") {
				t.Fatalf("expected note & accent preserved, got %+v", n)
			}
			if n.ID == "wl-root" {
				if !n.HasThumbnail || n.ThumbnailFile == "" {
					t.Fatalf("expected root thumbnail preserved on SLWP import: %+v", n)
				}
				if _, err := os.Stat(filepath.Join(freshDir, "worldlines", "thumbs", filepath.Base(n.ThumbnailFile))); err != nil {
					t.Fatalf("expected root thumb on disk: %v", err)
				}
			}
		}

		if _, err := worlds.SwitchWorldline(freshInst, "wl-root", true); err != nil {
			t.Fatalf("SwitchWorldline back to wl-root failed: %v", err)
		}
		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world", "level.dat")); got != "BEFORE_DRAGON" {
			t.Fatalf("expected BEFORE_DRAGON after switch, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world_nether", "DIM-1", "region", "r.0.0.mca")); got != "NETHER_V1" {
			t.Fatalf("expected NETHER_V1 after switch, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(freshDir, "slwp_world_the_end", "DIM1", "region", "r.0.0.mca")); got != "END_V1" {
			t.Fatalf("expected END_V1 after switch, got %q", got)
		}
	})

	// Subtest B: Existing Paper target merge (preserve existing world + shift imported nodes)
	t.Run("ExistingPaperTargetMerge", func(t *testing.T) {
		exDir := filepath.Join(st.ServersDir(), "paper-existing")
		_ = os.MkdirAll(filepath.Join(exDir, "world"), 0o755)
		_ = os.WriteFile(filepath.Join(exDir, "world", "level.dat"), []byte("EXISTING_WORLD"), 0o644)
		exInst := models.ServerInstance{
			ID:          "paper-existing",
			Name:        "Paper Existing",
			Engine:      models.EnginePaper,
			ActiveWorld: "world",
			Path:        exDir,
		}
		_ = st.SaveInstance(exInst)

		exGraph, err := worlds.LoadWorldlineGraph(exInst)
		if err != nil {
			t.Fatal(err)
		}
		rootY := exGraph.Nodes[0].Y

		tmpIn := filepath.Join(t.TempDir(), "merge.slwp")
		_ = os.WriteFile(tmpIn, slwpRaw, 0o644)
		impJob, err := pm.StartImportFromTempFile(tmpIn, expDone.Filename, exInst.ID, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		impDone := waitForJobDone(t, pm, impJob.ID)
		if impDone.Error != "" {
			t.Fatalf("existing Paper SLWP merge failed: %+v", impDone)
		}

		// Existing live world remains untouched until user switches
		if got := readFileMust(t, filepath.Join(exDir, "world", "level.dat")); got != "EXISTING_WORLD" {
			t.Fatalf("expected existing world preserved, got %q", got)
		}

		mergedGraph, err := worlds.LoadWorldlineGraph(exInst)
		if err != nil {
			t.Fatal(err)
		}
		if len(mergedGraph.Nodes) != 3 || mergedGraph.ActiveNodeID != "wl-root" {
			t.Fatalf("expected 3 merged nodes with existing active root, got %+v", mergedGraph)
		}

		seenIDs := make(map[string]bool)
		var importedRootID string
		for _, n := range mergedGraph.Nodes {
			if seenIDs[n.ID] {
				t.Fatalf("duplicate node ID after merge: %s", n.ID)
			}
			seenIDs[n.ID] = true
			if n.ID != "wl-root" {
				if n.Y < rootY+200 {
					t.Fatalf("expected imported node %s shifted down (rootY=%.0f, got %.0f)", n.ID, rootY, n.Y)
				}
				if strings.Contains(n.Name, "Alpha") {
					importedRootID = n.ID
				}
			}
		}
		if importedRootID == "" {
			t.Fatal("failed to locate imported Alpha node after merge")
		}

		// Jump from existing server world directly onto the imported Alpha branch
		updatedGraph, err := worlds.SwitchWorldline(exInst, importedRootID, true)
		if err != nil {
			t.Fatalf("SwitchWorldline onto merged node failed: %v", err)
		}
		if updatedGraph.ActiveNodeID != importedRootID {
			t.Fatalf("expected active node %s, got %s", importedRootID, updatedGraph.ActiveNodeID)
		}
		if got := readFileMust(t, filepath.Join(exDir, impDone.ServerName, "level.dat")); got != "BEFORE_DRAGON" {
			t.Fatalf("expected imported BEFORE_DRAGON on merged world %s, got %q", impDone.ServerName, got)
		}
		if got := readFileMust(t, filepath.Join(exDir, impDone.ServerName+"_nether", "DIM-1", "region", "r.0.0.mca")); got != "NETHER_V1" {
			t.Fatalf("expected imported NETHER_V1 on merged world, got %q", got)
		}
	})

	// Subtest C: Cross-engine Paper -> Fabric import keeps DIM-1 & DIM1 inside world directory
	t.Run("CrossEnginePaperToFabric", func(t *testing.T) {
		fabDir := filepath.Join(st.ServersDir(), "fabric-dst")
		_ = os.MkdirAll(fabDir, 0o755)
		fabInst := models.ServerInstance{
			ID:          "fabric-dst",
			Name:        "Fabric Dest",
			Engine:      models.EngineFabric,
			ActiveWorld: "world",
			Path:        fabDir,
		}
		_ = st.SaveInstance(fabInst)

		tmpIn := filepath.Join(t.TempDir(), "fabric.slwp")
		_ = os.WriteFile(tmpIn, slwpRaw, 0o644)
		impJob, err := pm.StartImportFromTempFile(tmpIn, expDone.Filename, fabInst.ID, "fabric_world", "", "")
		if err != nil {
			t.Fatal(err)
		}
		impDone := waitForJobDone(t, pm, impJob.ID)
		if impDone.Error != "" {
			t.Fatalf("Fabric SLWP import failed: %+v", impDone)
		}

		if got := readFileMust(t, filepath.Join(fabDir, "fabric_world", "DIM-1", "region", "r.0.0.mca")); got != "NETHER_V2" {
			t.Fatalf("expected unified Fabric DIM-1 inside fabric_world, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(fabDir, "fabric_world", "DIM1", "region", "r.0.0.mca")); got != "END_V2" {
			t.Fatalf("expected unified Fabric DIM1 inside fabric_world, got %q", got)
		}
		if _, err := os.Stat(filepath.Join(fabDir, "fabric_world_nether")); !os.IsNotExist(err) {
			t.Fatal("Fabric target should not receive Paper _nether split directory")
		}

		if _, err := worlds.SwitchWorldline(fabInst, "wl-root", true); err != nil {
			t.Fatalf("SwitchWorldline on Fabric failed: %v", err)
		}
		if got := readFileMust(t, filepath.Join(fabDir, "fabric_world", "level.dat")); got != "BEFORE_DRAGON" {
			t.Fatalf("expected BEFORE_DRAGON on Fabric after switch, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(fabDir, "fabric_world", "DIM-1", "region", "r.0.0.mca")); got != "NETHER_V1" {
			t.Fatalf("expected NETHER_V1 inside fabric_world/DIM-1 after switch, got %q", got)
		}
	})
}

func TestSLWPLegacyWorldFilesAndFolderOnlyFallback(t *testing.T) {
	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pm := NewManager(st)

	// Subtest A: Legacy world_files/... archive
	t.Run("LegacyWorldFiles", func(t *testing.T) {
		dstDir := filepath.Join(st.ServersDir(), "legacy-dst")
		_ = os.MkdirAll(dstDir, 0o755)
		dstInst := models.ServerInstance{
			ID:          "legacy-dst",
			Name:        "Legacy Dst",
			Engine:      models.EnginePaper,
			ActiveWorld: "world",
			Path:        dstDir,
		}
		_ = st.SaveInstance(dstInst)

		arcPath := filepath.Join(t.TempDir(), "legacy.slwp")
		f, _ := os.Create(arcPath)
		zw := zip.NewWriter(f)
		mw, _ := zw.Create(ManifestFilename)
		_, _ = mw.Write([]byte(`{"formatVersion":1,"packageType":"slwp","worldName":"legacy_w","edition":"java"}`))
		ow, _ := zw.Create("world_files/overworld/level.dat")
		_, _ = ow.Write([]byte("LEGACY_OVER"))
		nw, _ := zw.Create("world_files/nether/DIM-1/nether.dat")
		_, _ = nw.Write([]byte("LEGACY_NETHER"))
		_ = zw.Close()
		_ = f.Close()

		impJob, err := pm.StartImportFromTempFile(arcPath, "legacy.slwp", dstInst.ID, "legacy_realm", "", "")
		if err != nil {
			t.Fatal(err)
		}
		impDone := waitForJobDone(t, pm, impJob.ID)
		if impDone.Error != "" {
			t.Fatalf("legacy SLWP import failed: %+v", impDone)
		}
		if got := readFileMust(t, filepath.Join(dstDir, "legacy_realm", "level.dat")); got != "LEGACY_OVER" {
			t.Fatalf("expected LEGACY_OVER, got %q", got)
		}
		if got := readFileMust(t, filepath.Join(dstDir, "legacy_realm_nether", "DIM-1", "nether.dat")); got != "LEGACY_NETHER" {
			t.Fatalf("expected LEGACY_NETHER, got %q", got)
		}
	})

	// Subtest B: Folder-only .slwp archive without worldlines/graph.json auto-discovers folders into Line-Graph
	t.Run("FolderOnlyAutoDiscovery", func(t *testing.T) {
		dstDir := filepath.Join(st.ServersDir(), "discover-dst")
		_ = os.MkdirAll(dstDir, 0o755)
		dstInst := models.ServerInstance{
			ID:          "discover-dst",
			Name:        "Discover Dst",
			Engine:      models.EnginePaper,
			ActiveWorld: "world",
			Path:        dstDir,
		}
		_ = st.SaveInstance(dstInst)

		arcPath := filepath.Join(t.TempDir(), "folders.slwp")
		f, _ := os.Create(arcPath)
		zw := zip.NewWriter(f)
		mw, _ := zw.Create(ManifestFilename)
		_, _ = mw.Write([]byte(`{"formatVersion":1,"packageType":"slwp","worldName":"discovered","edition":"java"}`))
		aw, _ := zw.Create("Alfa-Prime/level.dat")
		_, _ = aw.Write([]byte("ALFA"))
		bw, _ := zw.Create("Beta-Deney/level.dat")
		_, _ = bw.Write([]byte("BETA"))
		_ = zw.Close()
		_ = f.Close()

		impJob, err := pm.StartImportFromTempFile(arcPath, "folders.slwp", dstInst.ID, "disc_world", "", "")
		if err != nil {
			t.Fatal(err)
		}
		impDone := waitForJobDone(t, pm, impJob.ID)
		if impDone.Error != "" {
			t.Fatalf("folder-only SLWP import failed: %+v", impDone)
		}

		g, err := worlds.LoadWorldlineGraph(dstInst)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Nodes) != 2 {
			t.Fatalf("expected 2 auto-discovered nodes, got %+v", g)
		}
		if got := readFileMust(t, filepath.Join(dstDir, "disc_world", "level.dat")); got != "ALFA" {
			t.Fatalf("expected active discovered ALFA, got %q", got)
		}

		var betaID string
		for _, n := range g.Nodes {
			if n.Name == "Beta-Deney" {
				betaID = n.ID
			}
		}
		if betaID == "" {
			t.Fatalf("expected Beta-Deney node in discovered graph: %+v", g)
		}
		if _, err := worlds.SwitchWorldline(dstInst, betaID, true); err != nil {
			t.Fatalf("SwitchWorldline to Beta-Deney failed: %v", err)
		}
		if got := readFileMust(t, filepath.Join(dstDir, "disc_world", "level.dat")); got != "BETA" {
			t.Fatalf("expected BETA after switch, got %q", got)
		}
	})
}
