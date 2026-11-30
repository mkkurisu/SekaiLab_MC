package engine

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

//go:embed assets/SekaiLabChatHints.jar
var sekaiLabChatHintsJar []byte

const chatHintsJarFilename = "SekaiLabChatHints.jar"

// SyncChatHintsPlugin deploys or removes the embedded SekaiLabChatHints micro-plugin on Paper/Purpur
// servers and keeps its OP/allowlist player file synced with inst.ChatCommands settings.
func SyncChatHintsPlugin(inst models.ServerInstance) error {
	if strings.TrimSpace(inst.Path) == "" {
		return nil
	}
	if inst.Engine != models.EnginePaper && inst.Engine != models.EnginePurpur {
		return nil
	}

	pluginsDir := filepath.Join(inst.Path, "plugins")
	jarPath := filepath.Join(pluginsDir, chatHintsJarFilename)
	dataDir := filepath.Join(pluginsDir, "SekaiLabChatHints")
	allowedPath := filepath.Join(dataDir, "allowed.txt")

	cfg := inst.EffectiveChatCommands()
	if !cfg.Enabled && !inst.CustomSkinsAllowed() {
		_ = os.Remove(jarPath)
		return nil
	}

	if len(sekaiLabChatHintsJar) == 0 {
		return nil
	}
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return err
	}
	if existing, err := os.ReadFile(jarPath); err != nil || !bytes.Equal(existing, sekaiLabChatHintsJar) {
		if err := writeFileAtomicBytes(jarPath, sekaiLabChatHintsJar); err != nil {
			return err
		}
	}

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# SekaiLab MC extra allowed players for OP !sekai chat hints\n")
	if !cfg.Enabled {
		b.WriteString("# op-hints=disabled\n")
	} else {
		for _, p := range cfg.AllowedPlayers {
			if clean := strings.TrimSpace(p); clean != "" {
				b.WriteString(clean)
				b.WriteByte('\n')
			}
		}
	}
	return writeFileAtomicText(allowedPath, b.String())
}

func writeFileAtomicBytes(targetPath string, content []byte) error {
	tmp := targetPath + ".tmp"
	if err := os.WriteFile(tmp, content, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, targetPath); err != nil {
		_ = os.Remove(targetPath)
		if rErr := os.Rename(tmp, targetPath); rErr != nil {
			_ = os.Remove(tmp)
			return rErr
		}
	}
	return nil
}
