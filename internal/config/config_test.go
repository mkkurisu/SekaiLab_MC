package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mkkurisu/sekailab-mc/internal/config"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

func TestDetectSystemLanguageAndFixedArchiveSubdirs(t *testing.T) {
	t.Setenv("SEKAILAB_SYSTEM_LANG", "tr_TR.UTF-8")
	if got := config.DetectSystemLanguage(); got != "tr" {
		t.Fatalf("expected tr, got %q", got)
	}

	t.Setenv("SEKAILAB_SYSTEM_LANG", "en-US")
	if got := config.DetectSystemLanguage(); got != "en" {
		t.Fatalf("expected en, got %q", got)
	}

	root := t.TempDir()
	trDirs, err := config.EnsureArchiveSubdirs(root, "tr")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(trDirs.Mods) != "Modlar" || filepath.Base(trDirs.Skins) != "Skinler" || filepath.Base(trDirs.Templates) != "Şablonlar" {
		t.Fatalf("unexpected TR archive subdirs: %+v", trDirs)
	}
	for _, p := range []string{trDirs.Mods, trDirs.Skins, trDirs.Servers, trDirs.Worlds, trDirs.Templates} {
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			t.Fatalf("expected directory created at %s: %v", p, err)
		}
	}

	enDirs := config.ResolveArchiveSubdirs(root, "en")
	if filepath.Base(enDirs.Mods) != "Mods" || filepath.Base(enDirs.Worlds) != "World Backups" {
		t.Fatalf("unexpected EN archive subdirs: %+v", enDirs)
	}
}

func TestStorePreservesFixedSystemLanguageWhenUILanguageChanges(t *testing.T) {
	t.Setenv("SEKAILAB_SYSTEM_LANG", "tr")
	archDir := filepath.Join(t.TempDir(), "SekaiLab_Archive")
	t.Setenv("SEKAILAB_ARCHIVE_DIR", archDir)

	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := st.GetConfig()
	if cfg.SystemLanguage != "tr" || cfg.Language != "tr" || cfg.ArchiveDir != archDir {
		t.Fatalf("unexpected initial store config: %+v", cfg)
	}

	// Changing UI language to English must NOT overwrite SystemLanguage
	updated, err := st.UpdateConfig(func(c *models.AppConfig) {
		c.Language = "en"
		c.SystemLanguage = "en"
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Language != "en" {
		t.Fatalf("expected UI language updated to en, got %q", updated.Language)
	}
	if updated.SystemLanguage != "tr" {
		t.Fatalf("expected fixed SystemLanguage to stay tr, got %q", updated.SystemLanguage)
	}
}
