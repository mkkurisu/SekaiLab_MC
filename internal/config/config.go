package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

// DefaultDataDir resolves the writable configuration and server storage root.
func DefaultDataDir() string {
	if env := strings.TrimSpace(os.Getenv("SEKAILAB_DATA_DIR")); env != "" {
		return filepath.Clean(env)
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "SekaiLab-MC")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".sekailab-mc")
	}
	return filepath.Clean("./data")
}

// GeneratePairingToken generates a high-entropy pairing token for remote access.
func GeneratePairingToken() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "SL-FALLBACK-TOKEN-CHANGE-ME"
	}
	return "SL-" + strings.ToUpper(hex.EncodeToString(buf))
}

// DetectSystemLanguage returns the normalized OS language ("tr" or "en") used for
// initial UI selection and permanent archive file/directory naming.
func DetectSystemLanguage() string {
	if env := strings.ToLower(strings.TrimSpace(os.Getenv("SEKAILAB_SYSTEM_LANG"))); env != "" {
		if strings.HasPrefix(env, "tr") {
			return "tr"
		}
		return "en"
	}
	loc := strings.ToLower(strings.TrimSpace(detectOSLocale()))
	if strings.HasPrefix(loc, "tr") {
		return "tr"
	}
	return "en"
}

// DefaultArchiveDir resolves the OS-appropriate user-accessible SekaiLab MC archive folder.
func DefaultArchiveDir() string {
	if env := strings.TrimSpace(os.Getenv("SEKAILAB_ARCHIVE_DIR")); env != "" {
		return filepath.Clean(env)
	}
	return filepath.Clean(defaultOSArchiveDir())
}

// ArchiveSubdirs describes the fixed system-language folders inside the user's archive root.
type ArchiveSubdirs struct {
	Root      string `json:"root"`
	Mods      string `json:"mods"`
	Skins     string `json:"skins"`
	Servers   string `json:"servers"`
	Worlds    string `json:"worlds"`
	Templates string `json:"templates"`
}

// ResolveArchiveSubdirs computes permanent folder paths inside root keyed by systemLang.
func ResolveArchiveSubdirs(root, systemLang string) ArchiveSubdirs {
	cleanRoot := strings.TrimSpace(root)
	if cleanRoot == "" {
		cleanRoot = DefaultArchiveDir()
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(systemLang)), "tr") {
		return ArchiveSubdirs{
			Root:      cleanRoot,
			Mods:      filepath.Join(cleanRoot, "Modlar"),
			Skins:     filepath.Join(cleanRoot, "Skinler"),
			Servers:   filepath.Join(cleanRoot, "Sunucular"),
			Worlds:    filepath.Join(cleanRoot, "Dünya Yedekleri"),
			Templates: filepath.Join(cleanRoot, "Şablonlar"),
		}
	}
	return ArchiveSubdirs{
		Root:      cleanRoot,
		Mods:      filepath.Join(cleanRoot, "Mods"),
		Skins:     filepath.Join(cleanRoot, "Skins"),
		Servers:   filepath.Join(cleanRoot, "Servers"),
		Worlds:    filepath.Join(cleanRoot, "World Backups"),
		Templates: filepath.Join(cleanRoot, "Templates"),
	}
}

// EnsureArchiveSubdirs creates root and all 5 category archive subdirectories if missing.
func EnsureArchiveSubdirs(root, systemLang string) (ArchiveSubdirs, error) {
	dirs := ResolveArchiveSubdirs(root, systemLang)
	for _, p := range []string{dirs.Root, dirs.Mods, dirs.Skins, dirs.Servers, dirs.Worlds, dirs.Templates} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return dirs, err
		}
	}
	return dirs, nil
}

// DefaultAppConfig returns initial defaults for a fresh SekaiLab MC installation.
func DefaultAppConfig(dataDir string) models.AppConfig {
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	sysLang := DetectSystemLanguage()
	return models.AppConfig{
		DataDir:         dataDir,
		APIPort:         25580,
		BindAddress:     "127.0.0.1",
		RemoteEnabled:   false,
		PairingToken:    GeneratePairingToken(),
		Language:        sysLang,
		SystemLanguage:  sysLang,
		ArchiveDir:      DefaultArchiveDir(),
		PlayitAutoStart: false,
	}
}
