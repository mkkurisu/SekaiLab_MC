//go:build !windows

package config

import (
	"os"
	"path/filepath"
)

func defaultOSArchiveDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "SekaiLab_MC")
	}
	return filepath.Join(DefaultDataDir(), "archive")
}
