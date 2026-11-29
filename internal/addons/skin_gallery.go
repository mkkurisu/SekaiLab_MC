package addons

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/engine"
	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

var (
	craftyTrendingURL    = "https://api.crafty.gg/api/v2/skins/trending"
	craftySearchURL      = "https://api.crafty.gg/api/v2/skins"
	playerDBURL          = "https://playerdb.co/api/player/minecraft"
	mojangProfileURL     = "https://api.mojang.com/users/profiles/minecraft"
	mojangSessionURL     = "https://sessionserver.mojang.com/session/minecraft/profile"
	mojangTextureBaseURL = "https://textures.minecraft.net/texture"
	skinGalleryClient    = &http.Client{Timeout: 12 * time.Second}

	textureHashRe       = regexp.MustCompile(`^[a-fA-F0-9]{16,128}$`)
	minecraftUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_]{3,16}$`)
)

const skinGalleryUserAgent = "SekaiLabMC/1.0 (https://github.com/FutureGadgetLab/sekailab-mc)"

// IsValidTextureHash verifies that a skin texture hash is a clean hexadecimal Mojang texture ID.
func IsValidTextureHash(hash string) bool {
	return textureHashRe.MatchString(strings.TrimSpace(hash))
}

// ExtractTextureHash extracts and validates the lowercase Mojang texture hash from a textures.minecraft.net URL or bare hash.
func ExtractTextureHash(texURL string) string {
	s := strings.TrimSpace(texURL)
	if s == "" {
		return ""
	}
	if IsValidTextureHash(s) {
		return strings.ToLower(s)
	}
	if idx := strings.Index(strings.ToLower(s), "/texture/"); idx >= 0 {
		s = s[idx+len("/texture/"):]
	}
	if qIdx := strings.IndexAny(s, "?#/"); qIdx >= 0 {
		s = s[:qIdx]
	}
	s = strings.TrimSpace(s)
	if !IsValidTextureHash(s) {
		return ""
	}
	return strings.ToLower(s)
}

func buildOnlineSkinItem(id, name, author, source, variant, hash string, playersCount, viewsCount int) models.OnlineSkinItem {
	cleanHash := strings.ToLower(strings.TrimSpace(hash))
	short := cleanHash
	if len(short) > 8 {
		short = short[:8]
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "skin_" + short
	}
	v := strings.ToLower(strings.TrimSpace(variant))
	if v != "slim" {
		v = "classic"
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		cleanID = source + ":" + cleanHash
	}
	return models.OnlineSkinItem{
		ID:                 cleanID,
		Name:               cleanName,
		Author:             strings.TrimSpace(author),
		Source:             source,
		Variant:            v,
		TextureHash:        cleanHash,
		TextureURL:         "https://textures.minecraft.net/texture/" + cleanHash,
		PreviewURL:         "https://visage.surgeplay.com/full/192/" + cleanHash,
		FallbackPreviewURL: "https://mc-heads.net/body/" + cleanHash + "/120",
		PlayersCount:       playersCount,
		ViewsCount:         viewsCount,
	}
}

func getSkinGalleryJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", skinGalleryUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := skinGalleryClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func fetchCraftySkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, int, error) {
	var targetURL string
	if query == "" {
		targetURL = fmt.Sprintf("%s?page=%d", strings.TrimRight(craftyTrendingURL, "/"), page)
	} else {
		targetURL = fmt.Sprintf("%s?search=%s&page=%d", strings.TrimRight(craftySearchURL, "/"), url.QueryEscape(query), page)
	}

	var parsed struct {
		Success bool `json:"success"`
		Data    []struct {
			ID            string `json:"id"`
			Hash          string `json:"hash"`
			Slim          bool   `json:"slim"`
			Banned        bool   `json:"banned"`
			PlayersCount  int    `json:"players_count"`
			ViewsLifetime int    `json:"views_lifetime"`
			FirstPlayer   *struct {
				Username string `json:"username"`
			} `json:"first_player"`
		} `json:"data"`
	}
	if err := getSkinGalleryJSON(ctx, targetURL, &parsed); err != nil {
		return nil, 0, err
	}

	rawCount := len(parsed.Data)
	out := make([]models.OnlineSkinItem, 0, rawCount)
	for _, entry := range parsed.Data {
		if entry.Banned {
			continue
		}
		hash := ExtractTextureHash(entry.Hash)
		if hash == "" {
			continue
		}
		author := ""
		if entry.FirstPlayer != nil {
			author = strings.TrimSpace(entry.FirstPlayer.Username)
		}
		variant := "classic"
		if entry.Slim {
			variant = "slim"
		}
		out = append(out, buildOnlineSkinItem(
			entry.ID,
			author,
			author,
			"crafty",
			variant,
			hash,
			entry.PlayersCount,
			entry.ViewsLifetime,
		))
	}
	return out, rawCount, nil
}

func fetchPlayerDBSkin(ctx context.Context, username string) (*models.OnlineSkinItem, error) {
	targetURL := strings.TrimRight(playerDBURL, "/") + "/" + url.PathEscape(username)
	var parsed struct {
		Success bool `json:"success"`
		Data    struct {
			Player struct {
				ID          string `json:"id"`
				Username    string `json:"username"`
				SkinTexture string `json:"skin_texture"`
				Properties  []struct {
					Name  string `json:"name"`
					Value string `json:"value"`
				} `json:"properties"`
			} `json:"player"`
		} `json:"data"`
	}
	if err := getSkinGalleryJSON(ctx, targetURL, &parsed); err != nil {
		return nil, err
	}
	if !parsed.Success {
		return nil, fmt.Errorf("player not found in PlayerDB")
	}

	p := parsed.Data.Player
	variant := "classic"
	texURL := strings.TrimSpace(p.SkinTexture)
	for _, prop := range p.Properties {
		if prop.Name == "textures" && prop.Value != "" {
			v, u := extractTextureMetaFromValue(prop.Value)
			if v == "slim" {
				variant = "slim"
			}
			if u != "" {
				texURL = u
			}
			break
		}
	}

	hash := ExtractTextureHash(texURL)
	if hash == "" {
		return nil, fmt.Errorf("player skin texture not available")
	}
	displayName := strings.TrimSpace(p.Username)
	if displayName == "" {
		displayName = username
	}
	item := buildOnlineSkinItem(p.ID, displayName, displayName, "player", variant, hash, 0, 0)
	return &item, nil
}

func fetchMojangPlayerSkin(ctx context.Context, username string) (*models.OnlineSkinItem, error) {
	profURL := strings.TrimRight(mojangProfileURL, "/") + "/" + url.PathEscape(username)
	var prof struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := getSkinGalleryJSON(ctx, profURL, &prof); err != nil {
		return nil, err
	}
	if strings.TrimSpace(prof.ID) == "" {
		return nil, fmt.Errorf("mojang profile missing id")
	}

	sessURL := strings.TrimRight(mojangSessionURL, "/") + "/" + url.PathEscape(prof.ID)
	var sess struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"properties"`
	}
	if err := getSkinGalleryJSON(ctx, sessURL, &sess); err != nil {
		return nil, err
	}

	variant := "classic"
	texURL := ""
	for _, prop := range sess.Properties {
		if prop.Name == "textures" && prop.Value != "" {
			variant, texURL = extractTextureMetaFromValue(prop.Value)
			break
		}
	}
	hash := ExtractTextureHash(texURL)
	if hash == "" {
		return nil, fmt.Errorf("mojang skin texture not found")
	}
	displayName := strings.TrimSpace(sess.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(prof.Name)
	}
	if displayName == "" {
		displayName = username
	}
	item := buildOnlineSkinItem(prof.ID, displayName, displayName, "player", variant, hash, 0, 0)
	return &item, nil
}

func lookupPlayerSkin(ctx context.Context, username string) (*models.OnlineSkinItem, error) {
	item, err := fetchPlayerDBSkin(ctx, username)
	if err == nil && item != nil {
		return item, nil
	}
	return fetchMojangPlayerSkin(ctx, username)
}

// SearchOnlineSkins queries Crafty.gg trending/search plus exact Mojang/PlayerDB username lookup without API keys.
func SearchOnlineSkins(ctx context.Context, query string, page int) (models.OnlineSkinSearchResponse, error) {
	cleanQuery := strings.TrimSpace(query)
	if page < 1 {
		page = 1
	}

	resp := models.OnlineSkinSearchResponse{
		Query: cleanQuery,
		Page:  page,
		Skins: []models.OnlineSkinItem{},
	}

	if cleanQuery == "" {
		items, rawCount, err := fetchCraftySkins(ctx, "", page)
		if err != nil {
			return resp, fmt.Errorf(engine.Tr("çevrimiçi skin galerisi yüklenemedi: %w", "failed to load online skin gallery: %w"), err)
		}
		seen := make(map[string]bool, len(items))
		for _, item := range items {
			if seen[item.TextureHash] {
				continue
			}
			seen[item.TextureHash] = true
			resp.Skins = append(resp.Skins, item)
		}
		resp.HasMore = rawCount >= 10
		return resp, nil
	}

	var (
		wg          sync.WaitGroup
		craftyItems []models.OnlineSkinItem
		rawCount    int
		craftyErr   error

		playerItem *models.OnlineSkinItem
		playerErr  error
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		craftyItems, rawCount, craftyErr = fetchCraftySkins(ctx, cleanQuery, page)
	}()

	isPlayerLookup := page == 1 && minecraftUsernameRe.MatchString(cleanQuery)
	if isPlayerLookup {
		wg.Add(1)
		go func() {
			defer wg.Done()
			playerItem, playerErr = lookupPlayerSkin(ctx, cleanQuery)
		}()
	}

	wg.Wait()

	seen := make(map[string]bool, len(craftyItems)+1)
	if playerItem != nil && playerItem.TextureHash != "" {
		seen[playerItem.TextureHash] = true
		resp.Skins = append(resp.Skins, *playerItem)
	}
	for _, item := range craftyItems {
		if seen[item.TextureHash] {
			continue
		}
		seen[item.TextureHash] = true
		resp.Skins = append(resp.Skins, item)
	}
	resp.HasMore = rawCount >= 10

	if len(resp.Skins) == 0 && craftyErr != nil && (!isPlayerLookup || playerErr != nil) {
		return resp, fmt.Errorf(engine.Tr("çevrimiçi skin araması başarısız: %w", "online skin search failed: %w"), craftyErr)
	}
	return resp, nil
}

// DownloadMojangTexturePNG securely downloads raw skin PNG bytes from Mojang's official texture host using a validated hex hash.
func DownloadMojangTexturePNG(ctx context.Context, textureHash string) ([]byte, error) {
	cleanHash := ExtractTextureHash(textureHash)
	if cleanHash == "" {
		return nil, fmt.Errorf("%s", engine.Tr("geçersiz skin doku hash değeri", "invalid skin texture hash"))
	}

	targetURL := strings.TrimRight(mojangTextureBaseURL, "/") + "/" + cleanHash
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", skinGalleryUserAgent)

	resp, err := skinGalleryClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf(engine.Tr("skin PNG indirilemedi: %w", "failed to download skin PNG: %w"), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf(engine.Tr("skin dokusu indirilemedi (HTTP %d)", "skin texture download failed (HTTP %d)"), resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s", engine.Tr("indirilen skin dosyası boş", "downloaded skin file is empty"))
	}
	if len(raw) > 4<<20 {
		return nil, fmt.Errorf("%s", engine.Tr("PNG skin dosyası en fazla 4 MB olabilir", "PNG skin file cannot exceed 4 MB"))
	}
	return raw, nil
}
