package worlds

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

func TestExtractZipSlipBlocked(t *testing.T) {
	dir := t.TempDir()
	malZip := filepath.Join(dir, "evil.zip")
	f, err := os.Create(malZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("pwned"))
	_ = zw.Close()
	_ = f.Close()

	target := filepath.Join(dir, "extract")
	if err := ExtractZipSafe(malZip, target); err == nil {
		t.Fatalf("expected zip-slip error, got nil")
	}
}

func TestWorldImportBackupRestore(t *testing.T) {
	root := t.TempDir()
	inst := models.ServerInstance{
		ID:          "srv-w1",
		Engine:      models.EnginePaper,
		Path:        filepath.Join(root, "srv"),
		ActiveWorld: "world",
	}
	_ = os.MkdirAll(inst.Path, 0o755)

	// Create valid sample world zip
	sampleZip := filepath.Join(root, "sample.zip")
	f, _ := os.Create(sampleZip)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("my_adventure/level.dat")
	_, _ = w.Write([]byte("NBT_DUMMY"))
	_ = zw.Close()
	_ = f.Close()

	name, err := ImportWorld(inst, sampleZip, "adventure")
	if err != nil {
		t.Fatalf("ImportWorld failed: %v", err)
	}
	if name != "adventure" {
		t.Fatalf("expected world name adventure, got %s", name)
	}

	bkp, err := CreateBackup(inst, "adventure")
	if err != nil {
		t.Fatalf("CreateBackup failed: %v", err)
	}
	if bkp.Filename == "" {
		t.Fatalf("expected backup filename")
	}

	_ = os.RemoveAll(filepath.Join(inst.Path, "adventure"))
	if err := RestoreBackup(inst, bkp.Filename); err != nil {
		t.Fatalf("RestoreBackup failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(inst.Path, "adventure", "level.dat")); err != nil {
		t.Fatalf("expected restored level.dat: %v", err)
	}
}

func TestExtractBackupWorldNameAtHour20(t *testing.T) {
	if got := extractBackupWorldName("adventure_20261121_200414.zip"); got != "adventure" {
		t.Fatalf("got %q, want adventure", got)
	}
	if got := extractBackupWorldName("world_20_main_20261121_201500.zip"); got != "world_20_main" {
		t.Fatalf("got %q, want world_20_main", got)
	}
}

func TestPowerNukkitXWorldsSubdir(t *testing.T) {
	root := t.TempDir()
	inst := models.ServerInstance{
		ID:          "srv-pnx-w",
		Engine:      models.EnginePowerNukkitX,
		Path:        root,
		ActiveWorld: "world",
	}
	worldDir := filepath.Join(root, "worlds", "world")
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worldDir, "level.dat"), []byte("PNX"), 0o644); err != nil {
		t.Fatal(err)
	}

	list, err := ListWorlds(inst)
	if err != nil {
		t.Fatalf("ListWorlds(PNX) failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "world" || list[0].Edition != "bedrock" {
		t.Fatalf("unexpected PNX world list: %+v", list)
	}
	// When inst.Name is empty, DisplayName stays empty; when inst.Name is set, DisplayName reflects server name
	instNamed := inst
	instNamed.Name = "Kurisu Realm"
	listNamed, err := ListWorlds(instNamed)
	if err != nil {
		t.Fatalf("ListWorlds(named) failed: %v", err)
	}
	if len(listNamed) != 1 || listNamed[0].DisplayName != "Kurisu Realm" || listNamed[0].Name != "world" {
		t.Fatalf("expected DisplayName='Kurisu Realm' and Name='world', got %+v", listNamed)
	}

	exportZip := filepath.Join(t.TempDir(), "pnx-world.zip")
	if err := ExportWorldZip(inst, "world", exportZip); err != nil {
		t.Fatalf("ExportWorldZip(PNX) failed: %v", err)
	}
	if _, err := os.Stat(exportZip); err != nil {
		t.Fatalf("expected exported PNX world zip: %v", err)
	}
	if err := DeleteWorld(inst, "world"); err != nil {
		t.Fatalf("DeleteWorld(PNX) failed: %v", err)
	}
	if _, err := os.Stat(worldDir); !os.IsNotExist(err) {
		t.Fatalf("expected PNX world deleted, err=%v", err)
	}
}
