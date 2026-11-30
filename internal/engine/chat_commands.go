package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

const (
	chatCommandCooldown = 3 * time.Second
	reskinCooldown      = 5 * time.Second
)

var (
	logTimestampPrefixRe = regexp.MustCompile(`^(?:\[\d{2,4}[-/:]\d{2}[-/:]\d{2}(?:[T\s]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?)?(?:\s+[A-Z]+)?\]:?|\[\d{2}:\d{2}:\d{2}\]:?)\s*`)
	logThreadLevelRe     = regexp.MustCompile(`^(?:\[[^\]]*(?:INFO|WARN|ERROR|CHAT|Async Chat Thread[^\]]*|Server thread[^\]]*)\]:?|INFO:|WARN:|ERROR:|NO LOG FILE!\s*-\s*)\s*`)
	chatBracketPlayerRe  = regexp.MustCompile(`^<([^<>]{1,32})>\s+(!.*)$`)
	chatPrefixColonRe    = regexp.MustCompile(`^(?:\[[^\]]+\]\s+)*([A-Za-z0-9_.\-]{1,32})\s*(?::|»)\s+(!.*)$`)
)

// ParseChatCommand extracts player, normalized command ("help", "status", "backup", "worldline", "time", "weather", "save"),
// and optional argument from a Minecraft console chat line.
func ParseChatCommand(line string) (player, cmd, arg string, ok bool) {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "> ") {
		return "", "", "", false
	}

	// Strip iterative timestamp and log-level prefixes produced by Java/Paper/BDS loggers.
	for i := 0; i < 4; i++ {
		trimmed := logTimestampPrefixRe.ReplaceAllString(s, "")
		trimmed = logThreadLevelRe.ReplaceAllString(strings.TrimSpace(trimmed), "")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == s {
			break
		}
		s = trimmed
	}

	// Ignore daemon and server echoes so `say` output can never re-trigger itself.
	if s == "" ||
		strings.HasPrefix(s, "> ") ||
		strings.HasPrefix(s, "[Server]") ||
		strings.HasPrefix(s, "[SekaiLab") ||
		strings.HasPrefix(s, "[Auto-Backup]") ||
		strings.HasPrefix(s, "[Watchdog]") ||
		strings.HasPrefix(s, "[Eco]") ||
		strings.HasPrefix(s, "[Rcon]") {
		return "", "", "", false
	}

	if strings.HasPrefix(s, "[Not Secure] ") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "[Not Secure] "))
	}

	var msg string
	if m := chatBracketPlayerRe.FindStringSubmatch(s); len(m) == 3 {
		player = strings.TrimSpace(m[1])
		msg = strings.TrimSpace(m[2])
	} else if m := chatPrefixColonRe.FindStringSubmatch(s); len(m) == 3 {
		cand := strings.TrimSpace(m[1])
		lowerCand := strings.ToLower(cand)
		if lowerCand == "server" || lowerCand == "console" || lowerCand == "info" || lowerCand == "warn" || lowerCand == "error" || lowerCand == "rcon" {
			return "", "", "", false
		}
		player = cand
		msg = strings.TrimSpace(m[2])
	} else {
		return "", "", "", false
	}

	if player == "" || !strings.HasPrefix(msg, "!") {
		return "", "", "", false
	}

	normCmd, normArg, matched := parseBangCommand(msg)
	if !matched {
		return "", "", "", false
	}
	return player, normCmd, normArg, true
}

func parseBangCommand(msg string) (cmd, arg string, ok bool) {
	fields := strings.Fields(strings.TrimSpace(msg))
	if len(fields) == 0 {
		return "", "", false
	}
	first := strings.ToLower(fields[0])
	switch first {
	case "!", "!?", "!help", "!yardim", "!yardım":
		return "help", "", true
	case "!sekai":
		if len(fields) == 1 {
			return "help", "", true
		}
		sub := strings.ToLower(fields[1])
		rest := ""
		if len(fields) > 2 {
			rest = strings.Join(fields[2:], " ")
		}
		switch sub {
		case "help", "yardim", "yardım", "?":
			return "help", "", true
		case "durum", "status":
			return "status", "", true
		case "yedek", "backup":
			return "backup", "", true
		case "zaman", "worldline", "wl":
			return "worldline", strings.TrimSpace(rest), true
		case "saat", "time":
			return "time", strings.ToLower(strings.TrimSpace(rest)), true
		case "hava", "weather":
			return "weather", strings.ToLower(strings.TrimSpace(rest)), true
		case "kaydet", "save":
			return "save", "", true
		case "reskin":
			return "reskin", "", true
		default:
			return "", "", false
		}
	case "!durum", "!status":
		return "status", "", true
	case "!yedek", "!backup":
		return "backup", "", true
	case "!zaman", "!worldline":
		rest := ""
		if len(fields) > 1 {
			rest = strings.Join(fields[1:], " ")
		}
		return "worldline", strings.TrimSpace(rest), true
	case "!saat", "!time":
		rest := ""
		if len(fields) > 1 {
			rest = strings.Join(fields[1:], " ")
		}
		return "time", strings.ToLower(strings.TrimSpace(rest)), true
	case "!hava", "!weather":
		rest := ""
		if len(fields) > 1 {
			rest = strings.Join(fields[1:], " ")
		}
		return "weather", strings.ToLower(strings.TrimSpace(rest)), true
	case "!kaydet", "!save":
		return "save", "", true
	case "!reskin":
		// Always target only the issuing player; ignore any arguments.
		return "reskin", "", true
	default:
		return "", "", false
	}
}

func playerNameMatches(a, b string) bool {
	ca := strings.TrimSpace(a)
	cb := strings.TrimSpace(b)
	if ca == "" || cb == "" {
		return false
	}
	if strings.EqualFold(ca, cb) {
		return true
	}
	na := strings.TrimPrefix(ca, ".")
	nb := strings.TrimPrefix(cb, ".")
	return na != "" && strings.EqualFold(na, nb)
}

// IsPlayerAuthorizedForChatCmd verifies whether playerName is permitted to execute in-game !sekai commands.
func IsPlayerAuthorizedForChatCmd(inst models.ServerInstance, playerName string) bool {
	cfg := inst.EffectiveChatCommands()
	if !cfg.Enabled {
		return false
	}
	cleanPlayer := strings.TrimSpace(playerName)
	if cleanPlayer == "" {
		return false
	}
	if !cfg.RequireOP {
		return true
	}

	for _, allowed := range cfg.AllowedPlayers {
		if playerNameMatches(allowed, cleanPlayer) {
			return true
		}
	}

	if raw, err := os.ReadFile(filepath.Join(inst.Path, "ops.json")); err == nil {
		var ops []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &ops) == nil {
			for _, op := range ops {
				if playerNameMatches(op.Name, cleanPlayer) {
					return true
				}
			}
		}
	}

	for _, fname := range []string{"ops.txt", "sekailab-ops.txt"} {
		raw, err := os.ReadFile(filepath.Join(inst.Path, fname))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			entry := strings.TrimSpace(line)
			if entry == "" || strings.HasPrefix(entry, "#") {
				continue
			}
			if idx := strings.IndexByte(entry, ':'); idx > 0 {
				entry = strings.TrimSpace(entry[:idx])
			}
			if playerNameMatches(entry, cleanPlayer) {
				return true
			}
		}
	}

	return false
}

func mapTimeCommandArg(arg string) (mcArg string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "sabah", "gunduz", "gündüz", "day":
		return "day", true
	case "ogle", "öğle", "noon":
		return "noon", true
	case "aksam", "akşam", "sunset":
		return "sunset", true
	case "gece", "night":
		return "night", true
	default:
		return "", false
	}
}

func mapWeatherCommandArg(arg string) (mcArg string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "acik", "açık", "gunes", "güneş", "clear", "sun":
		return "clear", true
	case "yagmur", "yağmur", "rain":
		return "rain", true
	case "firtina", "fırtına", "thunder", "storm":
		return "thunder", true
	default:
		return "", false
	}
}

func (m *Manager) maybeDispatchChatCommand(id, line string) {
	player, cmd, arg, ok := ParseChatCommand(line)
	if !ok {
		return
	}
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return
	}

	now := time.Now()
	if cmd == "reskin" {
		if !inst.CustomSkinsAllowed() {
			return
		}
		key := strings.ToLower(strings.TrimSpace(player))
		m.mu.Lock()
		proc, running := m.procs[id]
		if !running || proc.stopping {
			m.mu.Unlock()
			return
		}
		if proc.lastReskinAt == nil {
			proc.lastReskinAt = make(map[string]time.Time)
		}
		if prev, exists := proc.lastReskinAt[key]; exists && now.Sub(prev) < reskinCooldown {
			m.mu.Unlock()
			return
		}
		proc.lastReskinAt[key] = now
		m.mu.Unlock()
		go m.executeChatCommand(id, player, cmd, "")
		return
	}

	if !IsPlayerAuthorizedForChatCmd(inst, player) {
		return
	}

	m.mu.Lock()
	proc, running := m.procs[id]
	if !running || proc.stopping {
		m.mu.Unlock()
		return
	}
	if !proc.lastChatCmdAt.IsZero() && now.Sub(proc.lastChatCmdAt) < chatCommandCooldown {
		m.mu.Unlock()
		return
	}
	proc.lastChatCmdAt = now
	m.mu.Unlock()

	go m.executeChatCommand(id, player, cmd, arg)
}

func (m *Manager) executeChatCommand(id, player, cmd, arg string) {
	m.appendConsole(id, "INFO", fmt.Sprintf(
		Tr("[Sohbet Komutu] %s -> !%s %s", "[Chat Command] %s -> !%s %s"),
		player, cmd, strings.TrimSpace(arg),
	))

	switch cmd {
	case "help":
		if inst, err := m.store.GetInstance(id); err == nil {
			_ = m.SendCommand(id, BuildOPHelpTellrawCommand(inst, player))
		} else {
			_ = m.SendCommand(id, "say "+Tr(
				"[SekaiLab] Komutlar: !durum | !yedek | !zaman <isim> | !saat sabah/gece | !hava acik/yagmur | !kaydet",
				"[SekaiLab] Commands: !status | !backup | !worldline <name> | !time day/night | !weather clear/rain | !save",
			))
		}

	case "status":
		metrics, err := m.GetMetrics(id)
		if err != nil {
			return
		}
		_ = m.SendCommand(id, "say "+fmt.Sprintf(
			Tr("[SekaiLab] TPS: %.1f | RAM: %.0f/%d MB | Oyuncular: %d/%d", "[SekaiLab] TPS: %.1f | RAM: %.0f/%d MB | Players: %d/%d"),
			metrics.TPS, metrics.MemoryUsedMB, metrics.MemoryMaxMB, metrics.PlayerCount, metrics.MaxPlayers,
		))

	case "backup":
		if _, err := m.PerformLiveBackup(context.Background(), id, false); err != nil {
			_ = m.SendCommand(id, "say "+fmt.Sprintf(Tr("[SekaiLab] Yedek basarisiz: %v", "[SekaiLab] Backup failed: %v"), err))
		}

	case "worldline":
		m.mu.Lock()
		snapFn := m.onWorldlineSnapshot
		m.mu.Unlock()
		if snapFn == nil {
			_ = m.SendCommand(id, "say "+Tr("[SekaiLab] Worldline modulu hazir degil.", "[SekaiLab] Worldline snapshot handler is not configured."))
			return
		}
		label := strings.TrimSpace(arg)
		if label == "" {
			label = fmt.Sprintf("Chat-%s-%s", player, time.Now().Format("1504"))
		}
		_ = m.SendCommand(id, "say "+fmt.Sprintf(Tr("[SekaiLab] Worldline noktasi olusturuluyor: %s...", "[SekaiLab] Creating Worldline checkpoint: %s..."), label))
		var created models.WorldlineNode
		err := m.WithLiveWorldFlush(context.Background(), id, func(inst models.ServerInstance) error {
			var snapErr error
			created, snapErr = snapFn(inst, label)
			return snapErr
		})
		if err != nil {
			_ = m.SendCommand(id, "say "+fmt.Sprintf(Tr("[SekaiLab] Worldline hatasi: %v", "[SekaiLab] Worldline failed: %v"), err))
			return
		}
		_ = m.SendCommand(id, "say "+fmt.Sprintf(
			Tr("[SekaiLab] Yeni Worldline: %s (Divergence %s)", "[SekaiLab] Worldline saved: %s (Divergence %s)"),
			created.Name, created.Divergence,
		))

	case "time":
		mcArg, ok := mapTimeCommandArg(arg)
		if !ok {
			_ = m.SendCommand(id, "say "+Tr("[SekaiLab] Kullanim: !saat sabah|ogle|aksam|gece", "[SekaiLab] Usage: !time day|noon|sunset|night"))
			return
		}
		_ = m.SendCommand(id, "time set "+mcArg)
		_ = m.SendCommand(id, "say "+fmt.Sprintf(Tr("[SekaiLab] Saat ayarlandi: %s", "[SekaiLab] Time set to %s"), mcArg))

	case "weather":
		mcArg, ok := mapWeatherCommandArg(arg)
		if !ok {
			_ = m.SendCommand(id, "say "+Tr("[SekaiLab] Kullanim: !hava acik|yagmur|firtina", "[SekaiLab] Usage: !weather clear|rain|thunder"))
			return
		}
		_ = m.SendCommand(id, "weather "+mcArg)
		_ = m.SendCommand(id, "say "+fmt.Sprintf(Tr("[SekaiLab] Hava durumu ayarlandi: %s", "[SekaiLab] Weather set to %s"), mcArg))

	case "save":
		inst, err := m.store.GetInstance(id)
		if err != nil {
			return
		}
		if inst.Engine == models.EngineBDS {
			_ = m.SendCommand(id, "save hold")
			_ = m.SendCommand(id, "save resume")
		} else {
			_ = m.SendCommand(id, "save-all")
		}
		_ = m.SendCommand(id, "say "+Tr("[SekaiLab] Dunya diske kaydedildi.", "[SekaiLab] World saved to disk."))

	case "reskin":
		inst, err := m.store.GetInstance(id)
		if err != nil {
			return
		}
		m.mu.Lock()
		reskinFn := m.onPlayerReskin
		m.mu.Unlock()
		if reskinFn == nil {
			_ = m.SendCommand(id, BuildPrivateNoticeCommand(inst, player, Tr(
				"[SekaiLab] Skin yenileme modulu hazir degil.",
				"[SekaiLab] Skin re-apply module is not configured.",
			), "red"))
			return
		}
		skinName, rErr := reskinFn(inst, player)
		if rErr != nil {
			switch {
			case errors.Is(rErr, ErrNoAssignedSkin):
				_ = m.SendCommand(id, BuildPrivateNoticeCommand(inst, player, Tr(
					"[SekaiLab] Senin icin atanmis ozel bir skin bulunamadi.",
					"[SekaiLab] No custom skin is assigned to you.",
				), "yellow"))
			case errors.Is(rErr, ErrSkinsRestorerMissing):
				_ = m.SendCommand(id, BuildPrivateNoticeCommand(inst, player, Tr(
					"[SekaiLab] SkinsRestorer eklentisi kurulu veya yuklu degil.",
					"[SekaiLab] SkinsRestorer plugin is not installed.",
				), "gold"))
			case errors.Is(rErr, ErrReskinUnsupported):
				_ = m.SendCommand(id, BuildPrivateNoticeCommand(inst, player, Tr(
					"[SekaiLab] !reskin yalnizca Java / Cross-Play sunucularinda desteklenir.",
					"[SekaiLab] !reskin is only supported on Java / Cross-Play servers.",
				), "gold"))
			default:
				_ = m.SendCommand(id, BuildPrivateNoticeCommand(inst, player, fmt.Sprintf(
					Tr("[SekaiLab] Skin yeniden atanamadi: %v", "[SekaiLab] Failed to re-apply skin: %v"),
					rErr,
				), "red"))
			}
			return
		}
		_ = m.SendCommand(id, BuildPrivateNoticeCommand(inst, player, fmt.Sprintf(
			Tr("[SekaiLab] Skinin yeniden atandi: %s", "[SekaiLab] Your skin has been re-applied: %s"),
			skinName,
		), "green"))
	}
}

type opHelpChip struct {
	Label   string
	Suggest string
	Color   string
	TipTR   string
	TipEN   string
}

var opHelpChips = []opHelpChip{
	{Label: "!durum", Suggest: "!durum", Color: "aqua", TipTR: "Anlık TPS, RAM ve oyuncu sayısı", TipEN: "Show live TPS, RAM & player count"},
	{Label: "!yedek", Suggest: "!yedek", Color: "green", TipTR: "5 sn geri sayımlı canlı yedek al", TipEN: "Take a live backup with countdown"},
	{Label: "!zaman", Suggest: "!zaman ", Color: "light_purple", TipTR: "Anlık Worldline noktası oluştur", TipEN: "Create a live Worldline checkpoint"},
	{Label: "!saat", Suggest: "!saat sabah", Color: "yellow", TipTR: "sabah | ogle | aksam | gece", TipEN: "day | noon | sunset | night"},
	{Label: "!hava", Suggest: "!hava acik", Color: "blue", TipTR: "acik | yagmur | firtina", TipEN: "clear | rain | thunder"},
	{Label: "!kaydet", Suggest: "!kaydet", Color: "gold", TipTR: "Dünyayı hemen diske yaz", TipEN: "Flush world to disk now"},
	{Label: "!reskin", Suggest: "!reskin", Color: "green", TipTR: "Kendi atanmış skinini yeniden uygula (tüm oyuncular)", TipEN: "Re-apply your own assigned skin (everyone)"},
}

// BuildPrivateNoticeCommand sends a private formatted message to a single player via tellraw (or say on PNX).
func BuildPrivateNoticeCommand(inst models.ServerInstance, playerName, message, color string) string {
	target := strings.TrimSpace(playerName)
	if target == "" {
		target = "@a"
	} else if strings.ContainsAny(target, " \t") {
		target = `"` + strings.ReplaceAll(target, `"`, `\"`) + `"`
	}
	if inst.Engine == models.EnginePowerNukkitX {
		return "say " + message
	}
	if inst.Engine == models.EngineBDS {
		raw, _ := json.Marshal(map[string]any{
			"rawtext": []map[string]string{{"text": message}},
		})
		return fmt.Sprintf("tellraw %s %s", target, string(raw))
	}
	if color == "" {
		color = "green"
	}
	raw, _ := json.Marshal([]map[string]any{
		{"text": message, "color": color},
	})
	return fmt.Sprintf("tellraw %s %s", target, string(raw))
}

// BuildOPHelpTellrawCommand constructs a private clickable tellraw command bar (1.21.5+ SNBT / legacy JSON / BDS rawtext)
// so authorized OPs receive interactive one-click / auto-fill chat command suggestions.
func BuildOPHelpTellrawCommand(inst models.ServerInstance, playerName string) string {
	target := strings.TrimSpace(playerName)
	if target == "" {
		target = "@a"
	} else if strings.ContainsAny(target, " \t") {
		target = `"` + strings.ReplaceAll(target, `"`, `\"`) + `"`
	}
	if inst.Engine == models.EnginePowerNukkitX {
		return "say " + Tr(
			"[SekaiLab OP] Komutlar: !durum | !yedek | !zaman <isim> | !saat sabah/gece | !hava acik/yagmur | !kaydet | !reskin",
			"[SekaiLab OP] Commands: !status | !backup | !worldline <name> | !time day/night | !weather clear/rain | !save | !reskin",
		)
	}
	if inst.Engine == models.EngineBDS {
		raw, _ := json.Marshal(map[string]any{
			"rawtext": []map[string]string{
				{"text": Tr(
					"§6[SekaiLab OP] §fKomutlar: §b!durum §7| §a!yedek §7| §d!zaman <ad> §7| §e!saat sabah/gece §7| §9!hava acik/yagmur §7| §6!kaydet §7| §a!reskin",
					"§6[SekaiLab OP] §fCommands: §b!status §7| §a!backup §7| §d!worldline <name> | §e!time day/night §7| §9!weather clear/rain §7| §6!save §7| §a!reskin",
				)},
			},
		})
		return fmt.Sprintf("tellraw %s %s", target, string(raw))
	}

	modern := UsesModernTextComponents(inst.Engine, inst.MCVersion)
	components := make([]any, 0, len(opHelpChips)*2+1)
	components = append(components, map[string]any{
		"text":  Tr("[SekaiLab OP] ", "[SekaiLab OP] "),
		"color": "gold",
		"bold":  true,
	})
	for i, chip := range opHelpChips {
		if i > 0 {
			components = append(components, map[string]any{"text": " ", "color": "dark_gray"})
		}
		tip := chip.TipTR
		if IsEnglish() {
			tip = chip.TipEN
		}
		if modern {
			components = append(components, map[string]any{
				"text":  "[" + chip.Label + "]",
				"color": chip.Color,
				"click_event": map[string]string{
					"action":  "suggest_command",
					"command": chip.Suggest,
				},
				"hover_event": map[string]any{
					"action": "show_text",
					"value":  map[string]string{"text": tip, "color": "gray"},
				},
			})
		} else {
			components = append(components, map[string]any{
				"text":  "[" + chip.Label + "]",
				"color": chip.Color,
				"clickEvent": map[string]string{
					"action": "suggest_command",
					"value":  chip.Suggest,
				},
				"hoverEvent": map[string]any{
					"action":   "show_text",
					"contents": tip,
				},
			})
		}
	}
	raw, _ := json.Marshal(components)
	return fmt.Sprintf("tellraw %s %s", target, string(raw))
}

func (m *Manager) maybeSendOPJoinHints(id, playerName string) {
	inst, err := m.store.GetInstance(id)
	if err != nil {
		return
	}
	cfg := inst.EffectiveChatCommands()
	if !cfg.Enabled || !IsPlayerAuthorizedForChatCmd(inst, playerName) {
		return
	}
	time.Sleep(3 * time.Second)
	if !m.IsRunning(id) {
		return
	}
	cs := m.getConsole(id)
	cs.mu.RLock()
	_, stillOnline := cs.players[playerName]
	cs.mu.RUnlock()
	if !stillOnline {
		return
	}
	_ = m.SendCommand(id, BuildOPHelpTellrawCommand(inst, playerName))
}
