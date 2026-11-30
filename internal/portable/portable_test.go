package portable

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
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
