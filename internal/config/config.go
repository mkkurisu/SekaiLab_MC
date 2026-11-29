package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

// DefaultDataDir resolves the writable configuration and server storage root.
// Preserves existing legacy SekaiLink-MC / MC-SekaiLink data directories automatically.
func DefaultDataDir() string {
	for _, envName := range []string{"SEKAILAB_DATA_DIR", "SEKAILINK_DATA_DIR"} {
		if env := strings.TrimSpace(os.Getenv(envName)); env != "" {
			return filepath.Clean(env)
		}
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		newDir := filepath.Join(cfgDir, "SekaiLab-MC")
		if _, err := os.Stat(newDir); err == nil {
			return newDir
		}
		for _, legacy := range []string{"SekaiLink-MC", "MC-SekaiLink"} {
			legacyDir := filepath.Join(cfgDir, legacy)
			if _, err := os.Stat(legacyDir); err == nil {
				return legacyDir
			}
		}
		return newDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		newDir := filepath.Join(home, ".sekailab-mc")
		if _, err := os.Stat(newDir); err == nil {
			return newDir
		}
		for _, legacy := range []string{".sekailink-mc", ".mc-sekailink"} {
			legacyDir := filepath.Join(home, legacy)
			if _, err := os.Stat(legacyDir); err == nil {
				return legacyDir
			}
		}
		return newDir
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

// DefaultAppConfig returns initial defaults for a fresh SekaiLab MC installation.
func DefaultAppConfig(dataDir string) models.AppConfig {
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	return models.AppConfig{
		DataDir:         dataDir,
		APIPort:         25580,
		BindAddress:     "127.0.0.1",
		RemoteEnabled:   false,
		PairingToken:    GeneratePairingToken(),
		Language:        "tr",
		PlayitAutoStart: false,
	}
}
