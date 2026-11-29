package addons

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

var (
	mineSkinGenerateURL = "https://api.mineskin.org/v2/generate"
	mineSkinClient      = &http.Client{Timeout: 60 * time.Second}
)

type skinsRestorerCustomSkinFile struct {
	SkinName    string `json:"skinName"`
	Value       string `json:"value"`
	Signature   string `json:"signature"`
	DataVersion int    `json:"dataVersion"`
}

// SanitizeSkinName converts an arbitrary label or filename into a safe SkinsRestorer custom skin identifier.
func SanitizeSkinName(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.TrimSuffix(s, ".png")
	s = strings.TrimSuffix(s, ".customskin")

	var b strings.Builder
	lastUnderscore := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
			lastUnderscore = (r == '_')
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
		if b.Len() >= 32 {
			break
		}
	}
	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return fmt.Sprintf("skin_%d", time.Now().Unix())
	}
	return out
}

// SanitizePlayerName validates a Minecraft / Floodgate player name to prevent invalid command input.
func SanitizePlayerName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 32 {
		return ""
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '.' || r == '-'
		if !ok {
			return ""
		}
	}
	return s
}

// NormalizeMinecraftSkinPNG validates a PNG skin and downscales HD Bedrock skins (e.g. 128x128) to Java 64x64.
func NormalizeMinecraftSkinPNG(raw []byte) (normalized []byte, resized bool, err error) {
	if len(raw) == 0 {
		return nil, false, fmt.Errorf("bos PNG dosyasi")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false, fmt.Errorf("gecerli bir PNG skin dosyasi degil: %w", err)
	}
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()

	if w == 64 && (h == 64 || h == 32) {
		return raw, false, nil
	}

	var targetW, targetH int
	switch {
	case w == h && w > 64 && w <= 512:
		targetW, targetH = 64, 64
	case w == h*2 && w > 64 && w <= 512:
		targetW, targetH = 64, 32
	default:
		return nil, false, fmt.Errorf("PNG skin boyutu 64x64, 64x32 veya kare 128x128 olmalidir (gelen: %dx%d)", w, h)
	}

	dst := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
	for y := 0; y < targetH; y++ {
		sy := bounds.Min.Y + (y*h)/targetH
		for x := 0; x < targetW; x++ {
			sx := bounds.Min.X + (x*w)/targetW
			dst.SetNRGBA(x, y, color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, false, fmt.Errorf("PNG yeniden kodlanamadi: %w", err)
	}
	return buf.Bytes(), true, nil
}

// UploadPNGToMineSkin submits a PNG skin to MineSkin v2 API (no API key required) to obtain Mojang-signed texture data.
func UploadPNGToMineSkin(ctx context.Context, pngBytes []byte, variant string) (value, signature, textureURL, finalVariant string, err error) {
	v := strings.ToLower(strings.TrimSpace(variant))
	if v != "slim" {
		v = "classic"
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="skin.png"`)
	h.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(h)
	if err != nil {
		return "", "", "", "", err
	}
	if _, err := part.Write(pngBytes); err != nil {
		return "", "", "", "", err
	}
	if err := writer.WriteField("variant", v); err != nil {
		return "", "", "", "", err
	}
	if err := writer.WriteField("visibility", "unlisted"); err != nil {
		return "", "", "", "", err
	}
	if err := writer.Close(); err != nil {
		return "", "", "", "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mineSkinGenerateURL, &body)
	if err != nil {
		return "", "", "", "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0 (FutureGadgetLab)")

	resp, err := mineSkinClient.Do(req)
	if err != nil {
		return "", "", "", "", fmt.Errorf("MineSkin baglanti hatasi: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", "", "", "", err
	}

	var parsed struct {
		Success bool `json:"success"`
		Skin    struct {
			Variant string `json:"variant"`
			Texture struct {
				Data struct {
					Value     string `json:"value"`
					Signature string `json:"signature"`
				} `json:"data"`
				URL struct {
					Skin string `json:"skin"`
				} `json:"url"`
			} `json:"texture"`
		} `json:"skin"`
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(respBytes, &parsed)

	if resp.StatusCode == http.StatusTooManyRequests {
		return "", "", "", "", fmt.Errorf("MineSkin geçici olarak yoğun (HTTP 429), lütfen birkaç saniye bekleyip tekrar deneyin")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !parsed.Success {
		if len(parsed.Errors) > 0 && parsed.Errors[0].Message != "" {
			return "", "", "", "", fmt.Errorf("MineSkin hatası (%d): %s", resp.StatusCode, parsed.Errors[0].Message)
		}
		return "", "", "", "", fmt.Errorf("MineSkin yüklemesi başarısız (HTTP %d)", resp.StatusCode)
	}

	value = strings.TrimSpace(parsed.Skin.Texture.Data.Value)
	signature = strings.TrimSpace(parsed.Skin.Texture.Data.Signature)
	if value == "" || signature == "" {
		return "", "", "", "", fmt.Errorf("MineSkin yaniti imzali skin dokusu icermiyor")
	}

	decVariant, decURL := extractTextureMetaFromValue(value)
	finalVariant = parsed.Skin.Variant
	if finalVariant == "" {
		finalVariant = decVariant
	}
	if finalVariant == "" {
		finalVariant = v
	}
	textureURL = parsed.Skin.Texture.URL.Skin
	if textureURL == "" {
		textureURL = decURL
	}
	return value, signature, textureURL, finalVariant, nil
}

func extractTextureMetaFromValue(encodedValue string) (variant, textureURL string) {
	if encodedValue == "" {
		return "classic", ""
	}
	raw, err := base64.StdEncoding.DecodeString(encodedValue)
	if err != nil {
		return "classic", ""
	}
	var payload struct {
		Textures struct {
			SKIN struct {
				URL      string `json:"url"`
				Metadata struct {
					Model string `json:"model"`
				} `json:"metadata"`
			} `json:"SKIN"`
		} `json:"textures"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "classic", ""
	}
	urlOut := strings.TrimSpace(payload.Textures.SKIN.URL)
	if strings.HasPrefix(urlOut, "http://textures.minecraft.net/") {
		urlOut = "https://" + strings.TrimPrefix(urlOut, "http://")
	}
	variantOut := "classic"
	if strings.EqualFold(payload.Textures.SKIN.Metadata.Model, "slim") {
		variantOut = "slim"
	}
	return variantOut, urlOut
}

const (
	skinAssignmentsFile       = ".sekailab-skins.json"
	legacySkinAssignmentsFile = ".sekailink-skins.json"
)

// PlayerSkinAssignment persists a user's selected custom skin per player so it survives offline saves and restarts.
type PlayerSkinAssignment struct {
	PlayerName string    `json:"playerName"`
	SkinName   string    `json:"skinName"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type skinsRestorerSkinIdentifier struct {
	Identifier string `json:"identifier"`
	Type       string `json:"type"`
}

type skinsRestorerPlayerFile struct {
	UniqueID                    string                       `json:"uniqueId"`
	SkinIdentifier              *skinsRestorerSkinIdentifier `json:"skinIdentifier,omitempty"`
	OfflineModeWarningDismissed bool                         `json:"offlineModeWarningDismissed"`
	DataVersion                 int                          `json:"dataVersion"`
}

// SkinModeForEngine returns the custom PNG skin handling mode supported by the given server engine.
func SkinModeForEngine(eng models.EngineType) string {
	switch eng {
	case models.EnginePaper, models.EnginePurpur, models.EngineFabric, models.EngineNeoForge:
		return "skinsrestorer"
	case models.EngineBDS, models.EnginePowerNukkitX:
		return "bedrock_pack"
	default:
		return "unsupported"
	}
}

// SkinsRestorerDataDir resolves the SkinsRestorer data directory for plugin-based or modded engines.
func SkinsRestorerDataDir(inst models.ServerInstance) string {
	if inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
		capDir := filepath.Join(inst.Path, "config", "SkinsRestorer")
		if fi, err := os.Stat(capDir); err == nil && fi.IsDir() {
			return capDir
		}
		return filepath.Join(inst.Path, "config", "skinsrestorer")
	}
	return filepath.Join(inst.Path, "plugins", "SkinsRestorer")
}

// SaveSkinsRestorerCustomSkin stores a Mojang-signed texture pair as a native SkinsRestorer .customskin file.
func SaveSkinsRestorerCustomSkin(inst models.ServerInstance, skinName, value, signature string) (models.CustomSkinInfo, error) {
	safeName := SanitizeSkinName(skinName)
	skinsDir := filepath.Join(SkinsRestorerDataDir(inst), "skins")
	if err := os.MkdirAll(skinsDir, 0o755); err != nil {
		return models.CustomSkinInfo{}, err
	}
	record := skinsRestorerCustomSkinFile{
		SkinName:    safeName,
		Value:       value,
		Signature:   signature,
		DataVersion: 1,
	}
	data, err := json.Marshal(record)
	if err != nil {
		return models.CustomSkinInfo{}, err
	}
	target := filepath.Join(skinsDir, safeName+".customskin")
	if err := writeAtomicBytes(target, data); err != nil {
		return models.CustomSkinInfo{}, err
	}
	variant, texURL := extractTextureMetaFromValue(value)
	return models.CustomSkinInfo{
		Name:       safeName,
		Variant:    variant,
		TextureURL: texURL,
		UpdatedAt:  time.Now().UTC(),
	}, nil
}

func writeAtomicBytes(target string, data []byte) error {
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(target)
		if err2 := os.Rename(tmp, target); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

// ListCustomSkins returns all .customskin definitions stored inside the server's SkinsRestorer skins directory.
func ListCustomSkins(inst models.ServerInstance) []models.CustomSkinInfo {
	skinsDir := filepath.Join(SkinsRestorerDataDir(inst), "skins")
	entries, err := os.ReadDir(skinsDir)
	if err != nil {
		return []models.CustomSkinInfo{}
	}
	out := make([]models.CustomSkinInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".customskin") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(skinsDir, e.Name()))
		if err != nil {
			continue
		}
		var sf skinsRestorerCustomSkinFile
		if err := json.Unmarshal(raw, &sf); err != nil {
			continue
		}
		name := sf.SkinName
		if name == "" {
			name = strings.TrimSuffix(e.Name(), ".customskin")
		}
		variant, texURL := extractTextureMetaFromValue(sf.Value)
		modTime := time.Now().UTC()
		if fi, statErr := e.Info(); statErr == nil {
			modTime = fi.ModTime().UTC()
		}
		out = append(out, models.CustomSkinInfo{
			Name:       name,
			Variant:    variant,
			TextureURL: texURL,
			UpdatedAt:  modTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// DeleteCustomSkin removes a .customskin file from the server's SkinsRestorer skins directory.
func DeleteCustomSkin(inst models.ServerInstance, skinName string) error {
	safeName := SanitizeSkinName(skinName)
	target := filepath.Join(SkinsRestorerDataDir(inst), "skins", safeName+".customskin")
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// HasSkinsRestorerPlugin checks whether a SkinsRestorer JAR exists in plugins/ (Paper/Purpur) or mods/ (Fabric/NeoForge).
func HasSkinsRestorerPlugin(inst models.ServerInstance) bool {
	sub := "plugins"
	if inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
		sub = "mods"
	}
	entries, err := os.ReadDir(filepath.Join(inst.Path, sub))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		lower := strings.ToLower(e.Name())
		if strings.HasSuffix(lower, ".jar") && strings.Contains(lower, "skinsrestorer") {
			return true
		}
	}
	return false
}

// ListKnownPlayerNames combines active online players, usercache.json entries, and persisted skin assignments.
func ListKnownPlayerNames(inst models.ServerInstance, onlinePlayers []models.PlayerInfo) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(onlinePlayers)+8)
	add := func(name string) {
		clean := SanitizePlayerName(name)
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if !seen[key] {
			seen[key] = true
			out = append(out, clean)
		}
	}
	for _, p := range onlinePlayers {
		add(p.Name)
	}
	for _, a := range loadAssignmentsMap(inst.Path) {
		add(a.PlayerName)
	}
	raw, err := os.ReadFile(filepath.Join(inst.Path, "usercache.json"))
	if err == nil {
		var cached []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &cached) == nil {
			for _, c := range cached {
				add(c.Name)
			}
		}
	}
	return out
}

// ResolveTargetPlayerName resolves user input against known player names, matching Bedrock "." prefixes automatically.
func ResolveTargetPlayerName(input string, knownPlayers []string) string {
	clean := SanitizePlayerName(input)
	if clean == "" {
		return ""
	}
	for _, kp := range knownPlayers {
		if strings.EqualFold(kp, clean) {
			return kp
		}
	}
	if !strings.HasPrefix(clean, ".") {
		prefixed := "." + clean
		for _, kp := range knownPlayers {
			if strings.EqualFold(kp, prefixed) {
				return kp
			}
		}
	}
	return clean
}

func loadAssignmentsMap(serverDir string) map[string]PlayerSkinAssignment {
	out := make(map[string]PlayerSkinAssignment)
	raw, err := os.ReadFile(filepath.Join(serverDir, skinAssignmentsFile))
	if err != nil {
		raw, err = os.ReadFile(filepath.Join(serverDir, legacySkinAssignmentsFile))
	}
	if err != nil {
		return out
	}
	var parsed map[string]PlayerSkinAssignment
	if json.Unmarshal(raw, &parsed) != nil {
		return out
	}
	for k, v := range parsed {
		clean := SanitizePlayerName(v.PlayerName)
		if clean == "" {
			clean = SanitizePlayerName(k)
		}
		if clean == "" || strings.TrimSpace(v.SkinName) == "" {
			continue
		}
		v.PlayerName = clean
		v.SkinName = SanitizeSkinName(v.SkinName)
		out[strings.ToLower(clean)] = v
	}
	return out
}

func saveAssignmentsMap(serverDir string, m map[string]PlayerSkinAssignment) error {
	if len(m) == 0 {
		for _, fname := range []string{skinAssignmentsFile, legacySkinAssignmentsFile} {
			target := filepath.Join(serverDir, fname)
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomicBytes(filepath.Join(serverDir, skinAssignmentsFile), data); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(serverDir, legacySkinAssignmentsFile))
	return nil
}

// LoadPlayerSkinAssignments returns a map of display player name -> assigned skin name.
func LoadPlayerSkinAssignments(serverDir string) map[string]string {
	m := loadAssignmentsMap(serverDir)
	out := make(map[string]string, len(m))
	for _, v := range m {
		out[v.PlayerName] = v.SkinName
	}
	return out
}

// LookupAssignedSkin finds an assigned skin for playerName (handling exact and Bedrock "." prefix).
func LookupAssignedSkin(serverDir, playerName string) string {
	clean := SanitizePlayerName(playerName)
	if clean == "" {
		return ""
	}
	m := loadAssignmentsMap(serverDir)
	if a, ok := m[strings.ToLower(clean)]; ok {
		return a.SkinName
	}
	if !strings.HasPrefix(clean, ".") {
		if a, ok := m[strings.ToLower("."+clean)]; ok {
			return a.SkinName
		}
	}
	return ""
}

// OfflinePlayerUUID computes Minecraft's deterministic UUIDv3 for "OfflinePlayer:<name>".
func OfflinePlayerUUID(name string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0f) | 0x30
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// LookupPlayerUUID looks up the player's UUID from usercache.json, or falls back to OfflinePlayerUUID for non-Floodgate Java names.
func LookupPlayerUUID(serverDir, playerName string) string {
	clean := SanitizePlayerName(playerName)
	if clean == "" {
		return ""
	}
	if raw, err := os.ReadFile(filepath.Join(serverDir, "usercache.json")); err == nil {
		var cached []struct {
			Name string `json:"name"`
			UUID string `json:"uuid"`
		}
		if json.Unmarshal(raw, &cached) == nil {
			for _, c := range cached {
				if strings.EqualFold(strings.TrimSpace(c.Name), clean) && strings.TrimSpace(c.UUID) != "" {
					return strings.TrimSpace(c.UUID)
				}
			}
		}
	}
	if !strings.HasPrefix(clean, ".") {
		return OfflinePlayerUUID(clean)
	}
	return ""
}

// SavePlayerSkinAssignment persists player->skin mapping and pre-writes SkinsRestorer's <uuid>.player file when UUID is known.
func SavePlayerSkinAssignment(inst models.ServerInstance, playerName, skinName string) error {
	clean := SanitizePlayerName(playerName)
	if clean == "" {
		return fmt.Errorf("gecersiz oyuncu adi")
	}
	safeSkin := SanitizeSkinName(skinName)

	m := loadAssignmentsMap(inst.Path)
	m[strings.ToLower(clean)] = PlayerSkinAssignment{
		PlayerName: clean,
		SkinName:   safeSkin,
		UpdatedAt:  time.Now().UTC(),
	}
	if err := saveAssignmentsMap(inst.Path, m); err != nil {
		return err
	}

	if uuid := LookupPlayerUUID(inst.Path, clean); uuid != "" {
		playersDir := filepath.Join(SkinsRestorerDataDir(inst), "players")
		if err := os.MkdirAll(playersDir, 0o755); err != nil {
			return err
		}
		pf := skinsRestorerPlayerFile{
			UniqueID: uuid,
			SkinIdentifier: &skinsRestorerSkinIdentifier{
				Identifier: safeSkin,
				Type:       "CUSTOM",
			},
			OfflineModeWarningDismissed: true,
			DataVersion:                 2,
		}
		data, err := json.Marshal(pf)
		if err != nil {
			return err
		}
		return writeAtomicBytes(filepath.Join(playersDir, uuid+".player"), data)
	}
	return nil
}

// ClearPlayerSkinAssignment removes the persisted skin assignment and SkinsRestorer .player override if present.
func ClearPlayerSkinAssignment(inst models.ServerInstance, playerName string) error {
	clean := SanitizePlayerName(playerName)
	if clean == "" {
		return fmt.Errorf("gecersiz oyuncu adi")
	}
	m := loadAssignmentsMap(inst.Path)
	matchedName := clean
	if a, ok := m[strings.ToLower(clean)]; ok {
		matchedName = a.PlayerName
		delete(m, strings.ToLower(clean))
	} else if !strings.HasPrefix(clean, ".") {
		dotKey := strings.ToLower("." + clean)
		if a, ok := m[dotKey]; ok {
			matchedName = a.PlayerName
			delete(m, dotKey)
		}
	}
	if err := saveAssignmentsMap(inst.Path, m); err != nil {
		return err
	}
	if uuid := LookupPlayerUUID(inst.Path, matchedName); uuid != "" {
		target := filepath.Join(SkinsRestorerDataDir(inst), "players", uuid+".player")
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// RemoveAssignmentsForSkin removes any player skin assignments pointing to the deleted skinName.
func RemoveAssignmentsForSkin(inst models.ServerInstance, skinName string) {
	safeSkin := SanitizeSkinName(skinName)
	m := loadAssignmentsMap(inst.Path)
	changed := false
	for k, v := range m {
		if strings.EqualFold(v.SkinName, safeSkin) {
			delete(m, k)
			changed = true
			if uuid := LookupPlayerUUID(inst.Path, v.PlayerName); uuid != "" {
				pfPath := filepath.Join(SkinsRestorerDataDir(inst), "players", uuid+".player")
				if raw, err := os.ReadFile(pfPath); err == nil {
					var pf skinsRestorerPlayerFile
					if json.Unmarshal(raw, &pf) == nil && pf.SkinIdentifier != nil && strings.EqualFold(pf.SkinIdentifier.Identifier, safeSkin) {
						_ = os.Remove(pfPath)
					}
				}
			}
		}
	}
	if changed {
		_ = saveAssignmentsMap(inst.Path, m)
	}
}

// PlayerSkinFileMatches returns true if the player's SkinsRestorer .player file already points to expectedSkin.
func PlayerSkinFileMatches(inst models.ServerInstance, playerName, expectedSkin string) bool {
	uuid := LookupPlayerUUID(inst.Path, playerName)
	if uuid == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(SkinsRestorerDataDir(inst), "players", uuid+".player"))
	if err != nil {
		return false
	}
	var pf skinsRestorerPlayerFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return false
	}
	return pf.SkinIdentifier != nil &&
		strings.EqualFold(pf.SkinIdentifier.Type, "CUSTOM") &&
		strings.EqualFold(pf.SkinIdentifier.Identifier, SanitizeSkinName(expectedSkin))
}

// --- Pure Bedrock .PNG Skin Pack Studio (BDS / PowerNukkitX) ---

type bedrockSkinMeta struct {
	Name      string    `json:"name"`
	Variant   string    `json:"variant"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ValidateBedrockSkinPNG verifies PNG header & supported Bedrock skin dimensions (64x64, 64x32, 128x128, 128x64, 256x256).
func ValidateBedrockSkinPNG(raw []byte) (w, h int, err error) {
	if len(raw) == 0 {
		return 0, 0, fmt.Errorf("bos PNG dosyasi")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, fmt.Errorf("gecerli bir PNG skin dosyasi degil: %w", err)
	}
	switch {
	case cfg.Width == 64 && (cfg.Height == 64 || cfg.Height == 32):
	case cfg.Width == 128 && (cfg.Height == 128 || cfg.Height == 64):
	case cfg.Width == 256 && cfg.Height == 256:
	default:
		return 0, 0, fmt.Errorf("Bedrock PNG skini 64x64, 64x32, 128x128 veya 256x256 olmalidir (gelen: %dx%d)", cfg.Width, cfg.Height)
	}
	return cfg.Width, cfg.Height, nil
}

// ResolveBedrockSkinsDir returns the server's custom PNG skin directory, preserving legacy sekailink_skins if present.
func ResolveBedrockSkinsDir(serverPath string) string {
	newDir := filepath.Join(serverPath, "sekailab_skins")
	if _, err := os.Stat(newDir); err == nil {
		return newDir
	}
	legacyDir := filepath.Join(serverPath, "sekailink_skins")
	if _, err := os.Stat(legacyDir); err == nil {
		return legacyDir
	}
	return newDir
}

// SaveBedrockSkinPNG saves a native-resolution PNG skin + metadata inside <serverDir>/sekailab_skins/.
func SaveBedrockSkinPNG(inst models.ServerInstance, skinName, variant string, raw []byte) (models.CustomSkinInfo, error) {
	w, h, err := ValidateBedrockSkinPNG(raw)
	if err != nil {
		return models.CustomSkinInfo{}, err
	}
	v := strings.ToLower(strings.TrimSpace(variant))
	if v != "slim" {
		v = "classic"
	}
	safeName := SanitizeSkinName(skinName)
	dir := ResolveBedrockSkinsDir(inst.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return models.CustomSkinInfo{}, err
	}
	if err := writeAtomicBytes(filepath.Join(dir, safeName+".png"), raw); err != nil {
		return models.CustomSkinInfo{}, err
	}
	now := time.Now().UTC()
	meta := bedrockSkinMeta{
		Name:      safeName,
		Variant:   v,
		Width:     w,
		Height:    h,
		UpdatedAt: now,
	}
	metaBytes, _ := json.Marshal(meta)
	_ = writeAtomicBytes(filepath.Join(dir, safeName+".meta.json"), metaBytes)
	return models.CustomSkinInfo{
		Name:       safeName,
		Variant:    v,
		Width:      w,
		Height:     h,
		TextureURL: fmt.Sprintf("/api/servers/%s/skins/%s/image", url.PathEscape(inst.ID), url.PathEscape(safeName)),
		UpdatedAt:  now,
	}, nil
}

// BedrockSkinPNGPath returns the filesystem path of a saved Bedrock PNG skin.
func BedrockSkinPNGPath(inst models.ServerInstance, skinName string) string {
	safeName := SanitizeSkinName(skinName)
	return filepath.Join(ResolveBedrockSkinsDir(inst.Path), safeName+".png")
}

// ListBedrockSkins lists custom Bedrock PNG skins saved in sekailab_skins/.
func ListBedrockSkins(inst models.ServerInstance) []models.CustomSkinInfo {
	dir := ResolveBedrockSkinsDir(inst.Path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []models.CustomSkinInfo{}
	}
	out := make([]models.CustomSkinInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		base := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		variant := "classic"
		w, h := 0, 0
		modTime := time.Now().UTC()
		if fi, statErr := e.Info(); statErr == nil {
			modTime = fi.ModTime().UTC()
		}
		if mRaw, mErr := os.ReadFile(filepath.Join(dir, base+".meta.json")); mErr == nil {
			var meta bedrockSkinMeta
			if json.Unmarshal(mRaw, &meta) == nil {
				if meta.Variant == "slim" {
					variant = "slim"
				}
				w, h = meta.Width, meta.Height
			}
		}
		if w == 0 || h == 0 {
			if f, fErr := os.Open(filepath.Join(dir, e.Name())); fErr == nil {
				if cfg, cfgErr := png.DecodeConfig(f); cfgErr == nil {
					w, h = cfg.Width, cfg.Height
				}
				_ = f.Close()
			}
		}
		out = append(out, models.CustomSkinInfo{
			Name:       base,
			Variant:    variant,
			Width:      w,
			Height:     h,
			TextureURL: fmt.Sprintf("/api/servers/%s/skins/%s/image", url.PathEscape(inst.ID), url.PathEscape(base)),
			UpdatedAt:  modTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// DeleteBedrockSkin removes a Bedrock PNG skin and its metadata file from sekailab_skins/.
func DeleteBedrockSkin(inst models.ServerInstance, skinName string) error {
	safeName := SanitizeSkinName(skinName)
	dir := ResolveBedrockSkinsDir(inst.Path)
	_ = os.Remove(filepath.Join(dir, safeName+".meta.json"))
	if err := os.Remove(filepath.Join(dir, safeName+".png")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func deterministicPackUUID(seed string) string {
	sum := sha256.Sum256([]byte("sekailab-skinpack:" + seed))
	sum[6] = (sum[6] & 0x0f) | 0x40
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// ExportBedrockSkinPack bundles one or all Bedrock PNG skins into a ready-to-import Bedrock skin_pack .mcpack archive.
func ExportBedrockSkinPack(inst models.ServerInstance, onlySkinName, destZip string) error {
	all := ListBedrockSkins(inst)
	var selected []models.CustomSkinInfo
	if strings.TrimSpace(onlySkinName) != "" {
		safeOnly := SanitizeSkinName(onlySkinName)
		for _, s := range all {
			if strings.EqualFold(s.Name, safeOnly) {
				selected = append(selected, s)
				break
			}
		}
	} else {
		selected = all
	}
	if len(selected) == 0 {
		return fmt.Errorf("disa aktarilacak PNG skin bulunamadi")
	}

	if err := os.MkdirAll(filepath.Dir(destZip), 0o755); err != nil {
		return err
	}
	f, err := os.Create(destZip)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)

	packID := "SekaiLabPack"
	packTitle := inst.Name + " Skins"
	if strings.TrimSpace(onlySkinName) != "" {
		packTitle = selected[0].Name + " Skin"
	}

	uuidSeed := inst.ID + ":" + onlySkinName
	manifest := map[string]any{
		"format_version": 1,
		"header": map[string]any{
			"name":    packTitle,
			"uuid":    deterministicPackUUID(uuidSeed + ":header"),
			"version": []int{1, 0, 0},
		},
		"modules": []map[string]any{
			{
				"type":    "skin_pack",
				"uuid":    deterministicPackUUID(uuidSeed + ":module"),
				"version": []int{1, 0, 0},
			},
		},
	}

	skinEntries := make([]map[string]any, 0, len(selected))
	var langLines strings.Builder
	langLines.WriteString(fmt.Sprintf("skinpack.%s=%s\n", packID, packTitle))
	for _, s := range selected {
		geom := "geometry.humanoid.custom"
		if s.Variant == "slim" {
			geom = "geometry.humanoid.customSlim"
		}
		skinEntries = append(skinEntries, map[string]any{
			"localization_name": s.Name,
			"geometry":          geom,
			"texture":           s.Name + ".png",
			"type":              "free",
		})
		langLines.WriteString(fmt.Sprintf("skin.%s.%s=%s\n", packID, s.Name, s.Name))
	}

	skinsJSON := map[string]any{
		"geometry":          "skinpacks/skins.json",
		"serialize_name":    packID,
		"localization_name": packID,
		"skins":             skinEntries,
	}

	writeZipJSON := func(name string, payload any) error {
		b, mErr := json.MarshalIndent(payload, "", "  ")
		if mErr != nil {
			return mErr
		}
		w, cErr := zw.Create(name)
		if cErr != nil {
			return cErr
		}
		_, wErr := w.Write(b)
		return wErr
	}

	if err := writeZipJSON("manifest.json", manifest); err != nil {
		return err
	}
	if err := writeZipJSON("skins.json", skinsJSON); err != nil {
		return err
	}
	for _, langPath := range []string{"texts/en_US.lang", "texts/tr_TR.lang"} {
		lw, lErr := zw.Create(langPath)
		if lErr != nil {
			return lErr
		}
		if _, wErr := lw.Write([]byte(langLines.String())); wErr != nil {
			return wErr
		}
	}
	for _, s := range selected {
		pngRaw, rErr := os.ReadFile(BedrockSkinPNGPath(inst, s.Name))
		if rErr != nil {
			return rErr
		}
		pw, cErr := zw.Create(s.Name + ".png")
		if cErr != nil {
			return cErr
		}
		if _, wErr := pw.Write(pngRaw); wErr != nil {
			return wErr
		}
	}
	return zw.Close()
}
