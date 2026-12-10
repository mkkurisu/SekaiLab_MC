package engine

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

// ReadProperties loads server.properties preserving key/value pairs.
func ReadProperties(serverDir string) (map[string]string, error) {
	path := filepath.Join(serverDir, "server.properties")
	props := DefaultJavaProperties()
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return props, nil
		}
		return nil, err
	}
	defer f.Close()

	props = make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		props[key] = val
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return props, nil
}

// WriteProperties saves server.properties cleanly sorted by key.
func WriteProperties(serverDir string, props map[string]string) error {
	if err := os.MkdirAll(serverDir, 0o755); err != nil {
		return err
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	var sb strings.Builder
	sb.WriteString("# SekaiLab MC managed server.properties\n")
	for _, k := range keys {
		sb.WriteString(fmt.Sprintf("%s=%s\n", k, props[k]))
	}
	path := filepath.Join(serverDir, "server.properties")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		return os.Rename(tmp, path)
	}
	return nil
}

func DefaultJavaProperties() map[string]string {
	return map[string]string{
		"motd":                              "SekaiLab MC Sunucusu",
		"server-port":                       "25565",
		"gamemode":                          "survival",
		"difficulty":                        "normal",
		"max-players":                       "20",
		"online-mode":                       "true",
		"enforce-secure-profile":            "true",
		"pvp":                               "true",
		"white-list":                        "false",
		"allow-flight":                      "false",
		"view-distance":                     "8",
		"simulation-distance":               "6",
		"sync-chunk-writes":                 "false",
		"network-compression-threshold":     "256",
		"entity-broadcast-range-percentage": "85",
		"level-name":                        "world",
		"level-seed":                        "",
		"enable-command-block":              "false",
		"spawn-protection":                  "0",
		"resource-pack":                     "",
		"resource-pack-sha1":                "",
		"require-resource-pack":             "false",
	}
}

func DefaultBedrockProperties() map[string]string {
	return map[string]string{
		"server-name":                     "SekaiLab MC Bedrock",
		"gamemode":                        "survival",
		"difficulty":                      "normal",
		"max-players":                     "20",
		"online-mode":                     "true",
		"disable-custom-skins":            "false",
		"allow-cheats":                    "false",
		"view-distance":                   "16",
		"tick-distance":                   "4",
		"level-name":                      "Bedrock level",
		"level-seed":                      "",
		"server-port":                     "19132",
		"server-portv6":                   "19133",
		"default-player-permission-level": "member",
	}
}

const defaultGeyserMTU = 1200

var (
	geyserAuthTypeRe          = regexp.MustCompile(`(?m)^(\s*auth-type:\s*).*$`)
	geyserConfigVerRe         = regexp.MustCompile(`(?m)^\s*config-version:\s*(\d+)`)
	geyserMTURe               = regexp.MustCompile(`(?m)^([ \t]*mtu:\s*)(\d+)(\s*(?:#.*)?)$`)
	geyserCommentedMTURe      = regexp.MustCompile(`(?m)^([ \t]*)#[ \t]*(mtu:\s*)(\d+)(\s*(?:#.*)?)$`)
	forceSkinTrustedRe        = regexp.MustCompile(`(?m)^(\s*force-skin-trusted:\s*).*$`)
	geyserThirdPartyCapesRe   = regexp.MustCompile(`(?m)^(\s*allow-third-party-capes:\s*).*$`)
	geyserThirdPartyEarsRe    = regexp.MustCompile(`(?m)^(\s*allow-third-party-ears:\s*).*$`)
	geyserCustomSkullsRe      = regexp.MustCompile(`(?m)^(\s*allow-custom-skulls:\s*).*$`)
	geyserCustomContentRe     = regexp.MustCompile(`(?m)^(\s*enable-custom-content:\s*).*$`)
	skinsRestorerPaperJoinRe  = regexp.MustCompile(`(?m)^(\s*enablePaperJoinListener:\s*).*$`)
	skinsRestorerDisableJoinRe = regexp.MustCompile(`(?m)^(\s*disableOnJoinSkins:\s*).*$`)
)

func setYAMLSubKey(content, parentKey, childKey, value string) string {
	lines := strings.Split(content, "\n")
	parentIndent := -1
	inParent := false
	changed := false

	for i, rawLine := range lines {
		lineNoCR := strings.TrimSuffix(rawLine, "\r")
		cr := ""
		if len(lineNoCR) != len(rawLine) {
			cr = "\r"
		}
		trimmed := strings.TrimSpace(lineNoCR)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(lineNoCR) - len(strings.TrimLeft(lineNoCR, " "))
		if !inParent {
			if strings.HasPrefix(trimmed, parentKey+":") && (len(trimmed) == len(parentKey)+1 || trimmed[len(parentKey)+1] == ' ') {
				parentIndent = indent
				inParent = true
			}
			continue
		}
		if indent <= parentIndent {
			break
		}
		if strings.HasPrefix(trimmed, childKey+":") {
			prefix := strings.Repeat(" ", indent) + childKey + ": "
			newLine := prefix + value + cr
			if newLine != rawLine {
				lines[i] = newLine
				changed = true
			}
			break
		}
	}
	if !changed {
		return content
	}
	return strings.Join(lines, "\n")
}

func upsertYAMLKeyValue(content, key, value string, re *regexp.Regexp) string {
	if re.MatchString(content) {
		return re.ReplaceAllString(content, "${1}"+value)
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + fmt.Sprintf("%s: %s\n", key, value)
}

func writeFileAtomicText(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		return os.Rename(tmp, path)
	}
	return nil
}

// SyncCustomSkins applies allowCustomSkins settings across BDS, PowerNukkitX, and GeyserMC configs
// so third-party / .mcpack skins remain visible to all players when enabled.
func SyncCustomSkins(inst models.ServerInstance) error {
	if inst.Path == "" {
		return nil
	}
	allowed := inst.CustomSkinsAllowed()
	allowedStr := "false"
	if allowed {
		allowedStr = "true"
	}

	switch inst.Engine {
	case models.EngineBDS:
		props := DefaultBedrockProperties()
		if _, err := os.Stat(filepath.Join(inst.Path, "server.properties")); err == nil {
			if loaded, err := ReadProperties(inst.Path); err == nil {
				props = loaded
			}
		}
		if allowed {
			props["disable-custom-skins"] = "false"
		} else {
			props["disable-custom-skins"] = "true"
		}
		if err := WriteProperties(inst.Path, props); err != nil {
			return err
		}

	case models.EnginePowerNukkitX:
		trustedVal := "true"
		if allowed {
			trustedVal = "false"
		}
		for _, cfgName := range []string{"pnx.yml", "nukkit.yml"} {
			cfgPath := filepath.Join(inst.Path, cfgName)
			raw, err := os.ReadFile(cfgPath)
			if err != nil {
				continue
			}
			updated := string(raw)
			if forceSkinTrustedRe.MatchString(updated) {
				updated = forceSkinTrustedRe.ReplaceAllString(updated, "${1}"+trustedVal)
			}
			if updated != string(raw) {
				_ = writeFileAtomicText(cfgPath, updated)
			}
		}

	default:
		geyserConfigs := []string{
			filepath.Join(inst.Path, "plugins", "Geyser-Spigot", "config.yml"),
			filepath.Join(inst.Path, "config", "Geyser-Fabric", "config.yml"),
			filepath.Join(inst.Path, "config", "Geyser-NeoForge", "config.yml"),
		}
		for _, cfgPath := range geyserConfigs {
			raw, err := os.ReadFile(cfgPath)
			if err != nil {
				continue
			}
			updated := string(raw)
			if geyserThirdPartyCapesRe.MatchString(updated) {
				updated = geyserThirdPartyCapesRe.ReplaceAllString(updated, "${1}"+allowedStr)
			}
			if geyserThirdPartyEarsRe.MatchString(updated) {
				updated = geyserThirdPartyEarsRe.ReplaceAllString(updated, "${1}"+allowedStr)
			}
			if geyserCustomSkullsRe.MatchString(updated) {
				updated = geyserCustomSkullsRe.ReplaceAllString(updated, "${1}"+allowedStr)
			}
			if geyserCustomContentRe.MatchString(updated) {
				updated = geyserCustomContentRe.ReplaceAllString(updated, "${1}true")
			} else if !geyserConfigVerRe.MatchString(updated) {
				updated = upsertYAMLKeyValue(updated, "enable-custom-content", "true", geyserCustomContentRe)
			}
			if updated != string(raw) {
				_ = writeFileAtomicText(cfgPath, updated)
			}
		}
		srPaths := []string{
			filepath.Join(inst.Path, "plugins", "SkinsRestorer", "config.yml"),
			filepath.Join(inst.Path, "config", "skinsrestorer", "config.yml"),
			filepath.Join(inst.Path, "config", "SkinsRestorer", "config.yml"),
		}
		for _, srCfgPath := range srPaths {
			srRaw, err := os.ReadFile(srCfgPath)
			if err != nil {
				continue
			}
			srUpdated := string(srRaw)
			if skinsRestorerPaperJoinRe.MatchString(srUpdated) {
				srUpdated = skinsRestorerPaperJoinRe.ReplaceAllString(srUpdated, "${1}true")
			}
			if skinsRestorerDisableJoinRe.MatchString(srUpdated) {
				srUpdated = skinsRestorerDisableJoinRe.ReplaceAllString(srUpdated, "${1}false")
			}
			srUpdated = setYAMLSubKey(srUpdated, "offlineModeWarning", "enabled", "false")
			srUpdated = setYAMLSubKey(srUpdated, "sound", "enabled", "false")
			if srUpdated != string(srRaw) {
				_ = writeFileAtomicText(srCfgPath, srUpdated)
			}
		}
	}
	_ = SyncChatHintsPlugin(inst)
	return nil
}

// syncGeyserMTU sets a tunnel-friendly RakNet MTU (1200) on Geyser configs to prevent UDP
// fragmentation over QUIC/TURN/Relay tunnels:
//   - Existing active `mtu: <N>` is lowered to 1200 only if still at an unconfigured upstream
//     default (1400 or 1492); any user-customized MTU is preserved untouched.
//   - Commented upstream default `# mtu: 1400` / `# mtu: 1492` is uncommented as `mtu: 1200`.
//   - Legacy configs (without `config-version:`) missing `mtu` get top-level `mtu: 1200`.
func syncGeyserMTU(content string) string {
	mtuStr := strconv.Itoa(defaultGeyserMTU)
	if geyserMTURe.MatchString(content) {
		return geyserMTURe.ReplaceAllStringFunc(content, func(line string) string {
			m := geyserMTURe.FindStringSubmatch(line)
			if len(m) < 4 {
				return line
			}
			if val, err := strconv.Atoi(m[2]); err == nil && (val == 1400 || val == 1492) {
				return m[1] + mtuStr + m[3]
			}
			return line
		})
	}
	if geyserCommentedMTURe.MatchString(content) {
		return geyserCommentedMTURe.ReplaceAllStringFunc(content, func(line string) string {
			m := geyserCommentedMTURe.FindStringSubmatch(line)
			if len(m) < 5 {
				return line
			}
			if val, err := strconv.Atoi(m[3]); err == nil && (val == 1400 || val == 1492) {
				return m[1] + m[2] + mtuStr + m[4]
			}
			return line
		})
	}
	if !geyserConfigVerRe.MatchString(content) {
		return upsertYAMLKeyValue(content, "mtu", mtuStr, geyserMTURe)
	}
	return content
}

// SyncGeyserTransport ensures Geyser 2.10+ configs enable both NetherNet and RakNet
// (needed for LAN/Android/legacy Bedrock clients), assign a non-colliding WebRTC UDP port,
// and apply a tunnel-friendly default MTU (1200) when still at an unconfigured upstream default.
func SyncGeyserTransport(inst models.ServerInstance) error {
	if inst.Path == "" || !inst.CrossPlay.Enabled ||
		inst.Engine == models.EngineBDS ||
		inst.Engine == models.EnginePowerNukkitX ||
		inst.Engine == models.EngineVanilla {
		return nil
	}
	webrtcPort := strconv.Itoa(geyserWebrtcPort(inst))
	geyserConfigs := []string{
		filepath.Join(inst.Path, "plugins", "Geyser-Spigot", "config.yml"),
		filepath.Join(inst.Path, "config", "Geyser-Fabric", "config.yml"),
		filepath.Join(inst.Path, "config", "Geyser-NeoForge", "config.yml"),
	}
	for _, cfgPath := range geyserConfigs {
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		updated := string(raw)
		updated = setYAMLSubKey(updated, "bedrock", "transport", "both")
		updated = setYAMLSubKey(updated, "bedrock", "webrtc-port", webrtcPort)
		updated = syncGeyserMTU(updated)
		if updated != string(raw) {
			_ = writeFileAtomicText(cfgPath, updated)
		}
	}
	return nil
}

// SyncServerSettings synchronizes offline authentication, custom skin policies, and Geyser transport settings.
func SyncServerSettings(inst models.ServerInstance) error {
	if err := SyncOfflineMode(inst); err != nil {
		return err
	}
	if err := SyncGeyserTransport(inst); err != nil {
		return err
	}
	return SyncCustomSkins(inst)
}

// ApplyInitialServerProperties writes initial EULA and server.properties settings (port, MOTD/name, level-name, level-seed).
func ApplyInitialServerProperties(inst models.ServerInstance) error {
	if inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX {
		eulaVal := "false"
		if inst.EULAAccepted {
			eulaVal = "true"
		}
		if err := os.WriteFile(filepath.Join(inst.Path, "eula.txt"), []byte("# SekaiLab MC\neula="+eulaVal+"\n"), 0o644); err != nil {
			return err
		}
		props, err := ReadProperties(inst.Path)
		if err != nil || len(props) == 0 {
			props = DefaultJavaProperties()
		}
		if inst.JavaPort > 0 {
			props["server-port"] = fmt.Sprintf("%d", inst.JavaPort)
		}
		if inst.Name != "" {
			props["motd"] = inst.Name + " | SekaiLab MC"
		}
		if inst.ActiveWorld != "" {
			props["level-name"] = inst.ActiveWorld
		}
		if seed := strings.TrimSpace(inst.WorldSeed); seed != "" {
			props["level-seed"] = seed
		}
		return WriteProperties(inst.Path, props)
	}

	props := DefaultBedrockProperties()
	propsPath := filepath.Join(inst.Path, "server.properties")
	if _, err := os.Stat(propsPath); err == nil {
		if loaded, rErr := ReadProperties(inst.Path); rErr == nil && len(loaded) > 0 {
			props = loaded
		}
	}
	if inst.BedrockPort > 0 {
		props["server-port"] = fmt.Sprintf("%d", inst.BedrockPort)
	}
	if inst.Name != "" {
		props["server-name"] = inst.Name
	}
	if inst.ActiveWorld != "" {
		props["level-name"] = inst.ActiveWorld
	}
	if seed := strings.TrimSpace(inst.WorldSeed); seed != "" {
		props["level-seed"] = seed
	}
	return WriteProperties(inst.Path, props)
}

// SyncOfflineMode updates server.properties and any existing GeyserMC config.yml
// so non-premium (offline) and premium authentication modes stay consistent across engines.
func SyncOfflineMode(inst models.ServerInstance) error {
	if inst.Path == "" {
		return nil
	}

	switch inst.Engine {
	case models.EngineBDS:
		props := DefaultBedrockProperties()
		if _, err := os.Stat(filepath.Join(inst.Path, "server.properties")); err == nil {
			if loaded, err := ReadProperties(inst.Path); err == nil {
				props = loaded
			}
		}
		if inst.OfflineMode {
			props["online-mode"] = "false"
		} else {
			props["online-mode"] = "true"
		}
		if err := WriteProperties(inst.Path, props); err != nil {
			return err
		}

	case models.EnginePowerNukkitX:
		props := DefaultBedrockProperties()
		if _, err := os.Stat(filepath.Join(inst.Path, "server.properties")); err == nil {
			if loaded, err := ReadProperties(inst.Path); err == nil {
				props = loaded
			}
		}
		if inst.OfflineMode {
			props["xbox-auth"] = "off"
		} else {
			props["xbox-auth"] = "on"
		}
		if err := WriteProperties(inst.Path, props); err != nil {
			return err
		}

	default:
		props, err := ReadProperties(inst.Path)
		if err != nil {
			return err
		}
		if inst.OfflineMode {
			props["online-mode"] = "false"
			props["enforce-secure-profile"] = "false"
		} else {
			props["online-mode"] = "true"
			props["enforce-secure-profile"] = "true"
		}
		if err := WriteProperties(inst.Path, props); err != nil {
			return err
		}
	}

	targetAuth := "online"
	if inst.CrossPlay.Enabled && inst.CrossPlay.Floodgate {
		targetAuth = "floodgate"
	} else if inst.OfflineMode {
		targetAuth = "offline"
	}

	geyserConfigs := []string{
		filepath.Join(inst.Path, "plugins", "Geyser-Spigot", "config.yml"),
		filepath.Join(inst.Path, "config", "Geyser-Fabric", "config.yml"),
		filepath.Join(inst.Path, "config", "Geyser-NeoForge", "config.yml"),
	}
	for _, cfgPath := range geyserConfigs {
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			continue
		}
		updated := geyserAuthTypeRe.ReplaceAllString(string(raw), "${1}"+targetAuth)
		if updated != string(raw) {
			tmp := cfgPath + ".tmp"
			if err := os.WriteFile(tmp, []byte(updated), 0o644); err == nil {
				if err := os.Rename(tmp, cfgPath); err != nil {
					_ = os.Remove(cfgPath)
					_ = os.Rename(tmp, cfgPath)
				}
			}
		}
	}
	return nil
}

// OptimizeLowLagProperties applies low-latency chunk, compression, and disk I/O defaults
// to an existing server's server.properties so tunnels and local hosts experience minimal lag.
func OptimizeLowLagProperties(inst models.ServerInstance) (map[string]string, error) {
	if inst.Path == "" {
		return nil, fmt.Errorf("sunucu dizini gecersiz")
	}
	var props map[string]string
	switch inst.Engine {
	case models.EngineBDS, models.EnginePowerNukkitX:
		props = DefaultBedrockProperties()
		if _, err := os.Stat(filepath.Join(inst.Path, "server.properties")); err == nil {
			if loaded, err := ReadProperties(inst.Path); err == nil {
				props = loaded
			}
		}
		props["view-distance"] = "10"
		props["tick-distance"] = "4"
	default:
		var err error
		props, err = ReadProperties(inst.Path)
		if err != nil {
			return nil, err
		}
		props["view-distance"] = "8"
		props["simulation-distance"] = "6"
		props["sync-chunk-writes"] = "false"
		props["network-compression-threshold"] = "256"
		props["entity-broadcast-range-percentage"] = "85"
	}
	if err := WriteProperties(inst.Path, props); err != nil {
		return nil, err
	}
	return props, nil
}
