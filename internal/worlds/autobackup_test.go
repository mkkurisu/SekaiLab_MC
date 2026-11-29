package worlds

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

func TestZipDirectorySkipsLockFiles(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "db"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "region"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{
		"level.dat":          "LEVEL",
		"session.lock":       "LOCKED",
		"db/LOCK":            "BDS_LOCKED",
		"region/r.0.0.mca":   "CHUNK_DATA",
	} {
		if err := os.WriteFile(filepath.Join(srcDir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	destZip := filepath.Join(t.TempDir(), "world.zip")
	if err := ZipDirectory(srcDir, destZip); err != nil {
		t.Fatalf("ZipDirectory failed: %v", err)
	}

	zr, err := zip.OpenReader(destZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
	}
	if !seen["level.dat"] || !seen["region/r.0.0.mca"] {
		t.Fatalf("expected level.dat and region file in zip, got %+v", seen)
	}
	if seen["session.lock"] || seen["db/LOCK"] {
		t.Fatalf("expected lock files excluded from zip, got %+v", seen)
	}
}

func TestCreateAutoBackupPrunesOnlyAutoBackupsAndRestores(t *testing.T) {
	srvDir := t.TempDir()
	worldDir := filepath.Join(srvDir, "world")
	bDir := filepath.Join(srvDir, "backups")
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worldDir, "level.dat"), []byte("AUTO_WORLD_V1"), 0o644); err != nil {
		t.Fatal(err)
	}

	inst := models.ServerInstance{
		ID:          "srv-auto",
		Engine:      models.EnginePaper,
		Path:        srvDir,
		ActiveWorld: "world",
	}

	manualName := "world_20261101_120000.zip"
	if err := os.WriteFile(filepath.Join(bDir, manualName), []byte("MANUAL"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	olderAutos := []string{
		"world_auto_20261101_010000.zip",
		"world_auto_20261101_020000.zip",
		"world_auto_20261101_030000.zip",
	}
	for i, name := range olderAutos {
		p := filepath.Join(bDir, name)
		if err := os.WriteFile(p, []byte("OLD"), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(time.Duration(i-5) * time.Hour)
		_ = os.Chtimes(p, ts, ts)
	}

	info, pruned, err := CreateAutoBackup(inst, 2)
	if err != nil {
		t.Fatalf("CreateAutoBackup failed: %v", err)
	}
	if !strings.Contains(info.Filename, "_auto_") {
		t.Fatalf("expected _auto_ in backup filename, got %q", info.Filename)
	}
	if pruned != 2 {
		t.Fatalf("expected 2 pruned older auto-backups, got %d", pruned)
	}
	if _, err := os.Stat(filepath.Join(bDir, manualName)); err != nil {
		t.Fatalf("manual backup must not be pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bDir, "world_auto_20261101_010000.zip")); !os.IsNotExist(err) {
		t.Fatalf("expected oldest auto backup removed")
	}
	if _, err := os.Stat(filepath.Join(bDir, "world_auto_20261101_030000.zip")); err != nil {
		t.Fatalf("expected newest previous auto backup preserved: %v", err)
	}

	// Verify restore works for _auto_ backups
	_ = os.RemoveAll(worldDir)
	if err := RestoreBackup(inst, info.Filename); err != nil {
		t.Fatalf("RestoreBackup(_auto_) failed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(worldDir, "level.dat"))
	if err != nil || string(raw) != "AUTO_WORLD_V1" {
		t.Fatalf("expected restored AUTO_WORLD_V1, got %q err=%v", string(raw), err)
	}
}
