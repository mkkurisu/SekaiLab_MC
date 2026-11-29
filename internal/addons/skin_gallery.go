package addons

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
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
	skinMCBaseURL          = "https://skinmc.net"
	needCoolerShoesBaseURL = "https://needcoolershoes.com"
	mcSkinsTopBaseURL      = "https://mcskins.top"
	mSkinsBaseURL          = "https://mskins.net"
	mineSkinListURL        = "https://api.mineskin.org/v2/skins"
	craftyTrendingURL      = "https://api.crafty.gg/api/v2/skins/trending"
	craftySearchURL        = "https://api.crafty.gg/api/v2/skins"
	playerDBURL            = "https://playerdb.co/api/player/minecraft"
	mojangProfileURL       = "https://api.mojang.com/users/profiles/minecraft"
	mojangSessionURL       = "https://sessionserver.mojang.com/session/minecraft/profile"
	mojangTextureBaseURL   = "https://textures.minecraft.net/texture"
	skinGalleryClient      = &http.Client{Timeout: 9 * time.Second}

	textureHashRe       = regexp.MustCompile(`^[a-fA-F0-9]{16,128}$`)
	minecraftUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_]{3,16}$`)

	skinMCAHrefRe        = regexp.MustCompile(`href="(?:https?://[^"/]+)?/skins/([a-f0-9\-]{36})"`)
	ncsCardRe            = regexp.MustCompile(`(?s)<a[^>]*aria-label="([^"]+)"[^>]*href="/skins/(\d+)/~[^"]*"`)
	ncsFallbackHrefRe    = regexp.MustCompile(`href="/skins/(\d+)/~([^"?#]+)"`)
	mcSkinsTopCardRe     = regexp.MustCompile(`(?s)<a[^>]*href="/skin/([a-zA-Z0-9_\-]+)"[^>]*>\s*(<img[^>]+>)\s*</a>`)
	mSkinsCardRe         = regexp.MustCompile(`(?s)<a[^>]*class="[^"]*skin_link[^"]*"[^>]*href="(?:https?://[^"/]+)?/en/skin/([A-Za-z0-9_\-]+)"[^>]*>(.*?)</a>`)
	imgDataSrcAttrRe     = regexp.MustCompile(`data-src="([^"]+)"`)
	imgSrcAttrRe         = regexp.MustCompile(`src="([^"]+)"`)
	imgAltAttrRe         = regexp.MustCompile(`alt="([^"]*)"`)

	skinMCPathRe  = regexp.MustCompile(`^/api/v1/renders/skins/[a-fA-F0-9\-]{36}/skin$`)
	ncsPathRe     = regexp.MustCompile(`^/skins/[0-9]+/download$`)
	mcSkinsPathRe = regexp.MustCompile(`^/assets/images/skin/[A-Za-z0-9_\-]+\.png$`)
	mSkinsPathRe  = regexp.MustCompile(`^/en/skin/[A-Za-z0-9_\-]+/download$`)
	mojangPathRe  = regexp.MustCompile(`^/texture/[a-fA-F0-9]{16,128}$`)
)

const (
	skinGalleryUserAgent = "SekaiLabMC/1.0 (https://github.com/FutureGadgetLab/sekailab-mc)"
	skinBrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	perSiteTimeout       = 6 * time.Second
)

var genericSkinThemeWords = map[string]bool{
	"girl": true, "boy": true, "anime": true, "knight": true, "samurai": true,
	"cat": true, "dog": true, "cute": true, "ninja": true, "demon": true,
	"pvp": true, "hoodie": true, "king": true, "queen": true, "princess": true,
	"prince": true, "robot": true, "hacker": true, "maid": true, "fox": true,
	"wolf": true, "angel": true, "vampire": true, "pirate": true, "astronaut": true,
	"zombie": true, "creeper": true, "skeleton": true, "enderman": true, "aesthetic": true,
	"dark": true, "pink": true, "blue": true, "red": true, "green": true,
	"black": true, "white": true, "steve": true, "alex": true, "gojo": true,
	"goku": true, "naruto": true, "luffy": true, "gamer": true, "emo": true,
	"goth": true, "elf": true, "wizard": true, "dragon": true, "bear": true,
	"panda": true, "bunny": true, "frog": true, "ghost": true, "clown": true,
	"military": true, "soldier": true, "police": true, "hero": true, "villain": true,
	"fire": true, "ice": true, "neon": true, "cyber": true, "cyberpunk": true,
	"gothic": true, "kawaii": true, "pastel": true, "winter": true, "summer": true,
	"christmas": true, "halloween": true, "rainbow": true, "galaxy": true, "space": true,
}

func isGenericSkinThemeWord(q string) bool {
	return genericSkinThemeWords[strings.ToLower(strings.TrimSpace(q))]
}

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

func buildHashSkinItem(id, name, author, source, sourceLabel, variant, hash string, playersCount, viewsCount int) models.OnlineSkinItem {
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
		SourceLabel:        sourceLabel,
		Variant:            v,
		TextureHash:        cleanHash,
		TextureURL:         "https://textures.minecraft.net/texture/" + cleanHash,
		PreviewURL:         "https://visage.surgeplay.com/full/192/" + cleanHash,
		FallbackPreviewURL: "https://mc-heads.net/body/" + cleanHash + "/120",
		PlayersCount:       playersCount,
		ViewsCount:         viewsCount,
	}
}

func httpGetBytes(ctx context.Context, rawURL, userAgent, accept string, maxBytes int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := skinGalleryClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

func getSkinGalleryJSON(ctx context.Context, rawURL string, out any) error {
	status, body, err := httpGetBytes(ctx, rawURL, skinGalleryUserAgent, "application/json", 2<<20)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("HTTP %d", status)
	}
	return json.Unmarshal(body, out)
}

func fetchHTMLPage(ctx context.Context, rawURL string) (string, int, error) {
	status, body, err := httpGetBytes(ctx, rawURL, skinBrowserUserAgent, "text/html,application/xhtml+xml,*/*", 2<<20)
	if err != nil {
		return "", status, err
	}
	return string(body), status, nil
}

func sanitizeTagSlug(query string) string {
	s := strings.ToLower(strings.TrimSpace(query))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if (r == ' ' || r == '-' || r == '_') && !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func resolveRelativeURL(base, rel string) string {
	r := strings.TrimSpace(rel)
	if r == "" {
		return ""
	}
	if strings.HasPrefix(r, "http://") || strings.HasPrefix(r, "https://") {
		return r
	}
	if strings.HasPrefix(r, "//") {
		return "https:" + r
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(r, "/")
}

func buildSkinPreviewEndpointURL(hash, downloadURL, variant string) string {
	q := url.Values{}
	if cleanHash := ExtractTextureHash(hash); cleanHash != "" {
		q.Set("hash", cleanHash)
	} else if dl := strings.TrimSpace(downloadURL); dl != "" {
		q.Set("url", dl)
	}
	if strings.EqualFold(strings.TrimSpace(variant), "slim") {
		q.Set("variant", "slim")
	}
	return "/api/skins/preview?" + q.Encode()
}

// 1. SkinMC.net
func fetchSkinMCSkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, bool, error) {
	base := strings.TrimRight(skinMCBaseURL, "/")
	var targetURL string
	if query == "" {
		targetURL = fmt.Sprintf("%s/skins?page=%d", base, page)
	} else {
		slug := sanitizeTagSlug(query)
		if slug == "" {
			return nil, false, nil
		}
		targetURL = fmt.Sprintf("%s/skins/tagged/%s?page=%d", base, url.PathEscape(slug), page)
	}

	pageHTML, status, err := fetchHTMLPage(ctx, targetURL)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status < 200 || status >= 300 {
		return nil, false, fmt.Errorf("SkinMC HTTP %d", status)
	}

	matches := skinMCAHrefRe.FindAllStringSubmatch(pageHTML, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]models.OnlineSkinItem, 0, 24)
	labelBase := SanitizeSkinName(query)
	if query == "" {
		labelBase = "skinmc"
	}

	for _, m := range matches {
		uuid := strings.ToLower(m[1])
		if seen[uuid] {
			continue
		}
		seen[uuid] = true
		short := uuid
		if len(short) > 6 {
			short = short[:6]
		}
		dlURL := fmt.Sprintf("%s/api/v1/renders/skins/%s/skin", base, uuid)
		out = append(out, models.OnlineSkinItem{
			ID:                 "skinmc:" + uuid,
			Name:               fmt.Sprintf("%s_%s", labelBase, short),
			Source:             "skinmc",
			SourceLabel:        "SkinMC",
			Variant:            "classic",
			DownloadURL:        dlURL,
			PreviewURL:         fmt.Sprintf("%s/api/v1/renders/skins/%s/full", base, uuid),
			FallbackPreviewURL: buildSkinPreviewEndpointURL("", dlURL, "classic"),
		})
		if len(out) >= 24 {
			break
		}
	}
	return out, len(out) >= 16, nil
}

// 2. NeedCoolerShoes.com
func fetchNeedCoolerShoesSkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, bool, error) {
	base := strings.TrimRight(needCoolerShoesBaseURL, "/")
	pathPart := "/gallery/skins"
	if page > 1 {
		pathPart = fmt.Sprintf("/gallery/skins/%d", page)
	}
	targetURL := base + pathPart
	if query != "" {
		targetURL += "?search=" + url.QueryEscape(query)
	}

	pageHTML, status, err := fetchHTMLPage(ctx, targetURL)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status < 200 || status >= 300 {
		return nil, false, fmt.Errorf("NeedCoolerShoes HTTP %d", status)
	}

	seen := make(map[string]bool)
	out := make([]models.OnlineSkinItem, 0, 24)

	addNCS := func(id, title string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		cleanTitle := strings.TrimSpace(html.UnescapeString(title))
		cleanTitle = strings.TrimPrefix(cleanTitle, "~")
		cleanTitle = strings.ReplaceAll(cleanTitle, "-", " ")
		if cleanTitle == "" {
			cleanTitle = "ncs_" + id
		}
		dlURL := fmt.Sprintf("%s/skins/%s/download", base, id)
		out = append(out, models.OnlineSkinItem{
			ID:                 "ncs:" + id,
			Name:               cleanTitle,
			Source:             "ncs",
			SourceLabel:        "NeedCoolerShoes",
			Variant:            "classic",
			DownloadURL:        dlURL,
			PreviewURL:         buildSkinPreviewEndpointURL("", dlURL, "classic"),
			FallbackPreviewURL: fmt.Sprintf("%s/skins/%s/social.png", base, id),
		})
	}

	for _, m := range ncsCardRe.FindAllStringSubmatch(pageHTML, -1) {
		addNCS(m[2], m[1])
		if len(out) >= 24 {
			break
		}
	}
	if len(out) < 24 {
		for _, m := range ncsFallbackHrefRe.FindAllStringSubmatch(pageHTML, -1) {
			addNCS(m[1], m[2])
			if len(out) >= 24 {
				break
			}
		}
	}
	hasMore := len(out) >= 12 || strings.Contains(pageHTML, fmt.Sprintf("/skins/%d?", page+1))
	return out, hasMore, nil
}

// 3. MCSkins.top
func fetchMCSkinsTopSkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, bool, error) {
	base := strings.TrimRight(mcSkinsTopBaseURL, "/")
	targetURL := base + "/"
	if query != "" {
		targetURL = fmt.Sprintf("%s/search?s=%s", base, url.QueryEscape(query))
	}

	pageHTML, status, err := fetchHTMLPage(ctx, targetURL)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status < 200 || status >= 300 {
		return nil, false, fmt.Errorf("MCSkins.top HTTP %d", status)
	}

	matches := mcSkinsTopCardRe.FindAllStringSubmatch(pageHTML, -1)
	seen := make(map[string]bool, len(matches))
	all := make([]models.OnlineSkinItem, 0, len(matches))

	for _, m := range matches {
		slug := strings.TrimSpace(m[1])
		imgTag := m[2]
		if slug == "" || seen[strings.ToLower(slug)] {
			continue
		}
		imgRel := ""
		if sm := imgSrcAttrRe.FindStringSubmatch(imgTag); len(sm) > 1 {
			imgRel = strings.TrimSpace(sm[1])
		}
		if !strings.Contains(imgRel, "/assets/images/p/") {
			continue
		}
		alt := ""
		if am := imgAltAttrRe.FindStringSubmatch(imgTag); len(am) > 1 {
			alt = strings.TrimSpace(html.UnescapeString(am[1]))
		}
		seen[strings.ToLower(slug)] = true
		if alt == "" {
			alt = slug
		}
		dlURL := fmt.Sprintf("%s/assets/images/skin/%s.png", base, slug)
		all = append(all, models.OnlineSkinItem{
			ID:                 "mcskins:" + slug,
			Name:               alt,
			Source:             "mcskins",
			SourceLabel:        "MCSkins.top",
			Variant:            "classic",
			DownloadURL:        dlURL,
			PreviewURL:         resolveRelativeURL(base, imgRel),
			FallbackPreviewURL: buildSkinPreviewEndpointURL("", dlURL, "classic"),
		})
	}

	const pageSize = 12
	start := (page - 1) * pageSize
	if start >= len(all) {
		return nil, false, nil
	}
	end := start + pageSize
	hasMore := end < len(all)
	if end > len(all) {
		end = len(all)
	}
	return all[start:end], hasMore, nil
}

// 4. MSkins.net
func fetchMSkinsNetSkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, bool, error) {
	base := strings.TrimRight(mSkinsBaseURL, "/")
	var targetURL string
	if query == "" {
		targetURL = fmt.Sprintf("%s/en/skins?page=%d", base, page)
	} else {
		targetURL = fmt.Sprintf("%s/en/search?q=%s&page=%d", base, url.QueryEscape(query), page)
	}

	pageHTML, status, err := fetchHTMLPage(ctx, targetURL)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status < 200 || status >= 300 {
		return nil, false, fmt.Errorf("MSkins HTTP %d", status)
	}

	matches := mSkinsCardRe.FindAllStringSubmatch(pageHTML, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]models.OnlineSkinItem, 0, 24)

	for _, m := range matches {
		slug := strings.TrimSpace(m[1])
		inner := m[2]
		if slug == "" || seen[strings.ToLower(slug)] {
			continue
		}
		seen[strings.ToLower(slug)] = true

		imgPath := ""
		if dm := imgDataSrcAttrRe.FindStringSubmatch(inner); len(dm) > 1 && !strings.Contains(dm[1], "blank.") {
			imgPath = dm[1]
		} else if sm := imgSrcAttrRe.FindStringSubmatch(inner); len(sm) > 1 && !strings.Contains(sm[1], "blank.") {
			imgPath = sm[1]
		}

		dlURL := fmt.Sprintf("%s/en/skin/%s/download", base, slug)
		localPreview := buildSkinPreviewEndpointURL("", dlURL, "classic")
		previewURL := localPreview
		fallbackPreview := ""
		if imgPath != "" && strings.Contains(imgPath, "/uploads/preview3d/") {
			previewURL = resolveRelativeURL(base, imgPath)
			fallbackPreview = localPreview
		}

		title := ""
		if am := imgAltAttrRe.FindStringSubmatch(inner); len(am) > 1 {
			title = strings.TrimSpace(html.UnescapeString(am[1]))
			for _, prefix := range []string{"Minecraft skin ", "minecraft skin "} {
				title = strings.TrimPrefix(title, prefix)
			}
			title = strings.TrimSpace(title)
		}
		if title == "" {
			title = strings.SplitN(slug, "-", 2)[0]
		}

		out = append(out, models.OnlineSkinItem{
			ID:                 "mskins:" + slug,
			Name:               title,
			Source:             "mskins",
			SourceLabel:        "MSkins",
			Variant:            "classic",
			DownloadURL:        dlURL,
			PreviewURL:         previewURL,
			FallbackPreviewURL: fallbackPreview,
		})
		if len(out) >= 24 {
			break
		}
	}
	return out, len(out) >= 12, nil
}

// 5. MineSkin v2 Gallery
func fetchMineSkinGallerySkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, bool, error) {
	if page > 1 {
		return nil, false, nil
	}
	base := strings.TrimRight(mineSkinListURL, "/")
	var targetURL string
	if query == "" {
		targetURL = base + "?size=16"
	} else {
		targetURL = fmt.Sprintf("%s?size=24&filter=%s", base, url.QueryEscape(query))
	}

	var parsed struct {
		Success bool `json:"success"`
		Skins   []struct {
			UUID    string  `json:"uuid"`
			ShortID string  `json:"shortId"`
			Name    *string `json:"name"`
			Texture string  `json:"texture"`
		} `json:"skins"`
	}
	if err := getSkinGalleryJSON(ctx, targetURL, &parsed); err != nil {
		return nil, false, err
	}

	qLower := strings.ToLower(strings.TrimSpace(query))
	out := make([]models.OnlineSkinItem, 0, len(parsed.Skins))
	for _, s := range parsed.Skins {
		hash := ExtractTextureHash(s.Texture)
		if hash == "" {
			continue
		}
		name := ""
		if s.Name != nil {
			name = strings.TrimSpace(*s.Name)
		}
		// Ensure keyword searches strictly match skin titles (avoids unnamed/random false positives).
		if qLower != "" {
			if name == "" || !strings.Contains(strings.ToLower(name), qLower) {
				continue
			}
		}
		if name == "" {
			short := hash
			if len(short) > 8 {
				short = short[:8]
			}
			name = "mineskin_" + short
		}
		id := s.UUID
		if id == "" {
			id = s.ShortID
		}
		out = append(out, buildHashSkinItem("mineskin:"+id, name, name, "mineskin", "MineSkin", "classic", hash, 0, 0))
	}
	return out, false, nil
}

// 6. Crafty.gg
func fetchCraftySkins(ctx context.Context, query string, page int) ([]models.OnlineSkinItem, bool, error) {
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
		return nil, false, err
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
		out = append(out, buildHashSkinItem(
			entry.ID,
			author,
			author,
			"crafty",
			"Crafty.gg",
			variant,
			hash,
			entry.PlayersCount,
			entry.ViewsLifetime,
		))
	}
	return out, rawCount >= 10, nil
}

// 7. PlayerDB + Mojang Player IGN lookup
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
	item := buildHashSkinItem(p.ID, displayName, displayName, "player", "Mojang", variant, hash, 0, 0)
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
	item := buildHashSkinItem(prof.ID, displayName, displayName, "player", "Mojang", variant, hash, 0, 0)
	return &item, nil
}

func lookupPlayerSkin(ctx context.Context, username string) (*models.OnlineSkinItem, error) {
	item, err := fetchPlayerDBSkin(ctx, username)
	if err == nil && item != nil {
		return item, nil
	}
	return fetchMojangPlayerSkin(ctx, username)
}

func skinDedupeKey(item models.OnlineSkinItem) string {
	if item.TextureHash != "" {
		return "hash:" + strings.ToLower(item.TextureHash)
	}
	if item.DownloadURL != "" {
		return "dl:" + strings.ToLower(item.DownloadURL)
	}
	return "id:" + item.ID
}

// SearchOnlineSkins searches all configured online skin providers with default options.
func SearchOnlineSkins(ctx context.Context, query string, page int) (models.OnlineSkinSearchResponse, error) {
	return SearchOnlineSkinsWithOptions(ctx, query, "all", "", page)
}

// SearchOnlineSkinsWithOptions queries one or all verified skin catalogs plus exact Mojang player lookup without API keys.
func SearchOnlineSkinsWithOptions(ctx context.Context, query, source, mode string, page int) (models.OnlineSkinSearchResponse, error) {
	cleanQuery := strings.TrimSpace(query)
	cleanSource := strings.ToLower(strings.TrimSpace(source))
	if cleanSource == "" {
		cleanSource = "all"
	}
	cleanMode := strings.ToLower(strings.TrimSpace(mode))
	if page < 1 {
		page = 1
	}

	resp := models.OnlineSkinSearchResponse{
		Query:  cleanQuery,
		Source: cleanSource,
		Page:   page,
		Skins:  []models.OnlineSkinItem{},
	}

	type providerFn func(context.Context, string, int) ([]models.OnlineSkinItem, bool, error)
	providersByID := map[string]providerFn{
		"skinmc":   fetchSkinMCSkins,
		"ncs":      fetchNeedCoolerShoesSkins,
		"mcskins":  fetchMCSkinsTopSkins,
		"mskins":   fetchMSkinsNetSkins,
		"mineskin": fetchMineSkinGallerySkins,
		"crafty":   fetchCraftySkins,
	}

	if cleanSource == "player" {
		if cleanQuery == "" {
			return resp, nil
		}
		if !minecraftUsernameRe.MatchString(cleanQuery) {
			return resp, fmt.Errorf("%s", engine.Tr("oyuncu araması için geçerli bir Minecraft kullanıcı adı girin (3-16 karakter)", "enter a valid Minecraft username (3-16 characters)"))
		}
		pCtx, cancel := context.WithTimeout(ctx, perSiteTimeout)
		defer cancel()
		item, err := lookupPlayerSkin(pCtx, cleanQuery)
		if err != nil {
			return resp, fmt.Errorf(engine.Tr("oyuncu skini bulunamadı: %w", "player skin not found: %w"), err)
		}
		if item != nil {
			resp.Skins = append(resp.Skins, *item)
		}
		return resp, nil
	}

	if cleanSource != "all" {
		fn, ok := providersByID[cleanSource]
		if !ok {
			return resp, fmt.Errorf(engine.Tr("bilinmeyen skin kaynağı: %s", "unknown skin source: %s"), cleanSource)
		}
		sCtx, cancel := context.WithTimeout(ctx, perSiteTimeout)
		defer cancel()
		items, hasMore, err := fn(sCtx, cleanQuery, page)
		if err != nil {
			return resp, fmt.Errorf(engine.Tr("skin galerisi yüklenemedi: %w", "failed to load skin gallery: %w"), err)
		}
		resp.Skins = append(resp.Skins, items...)
		resp.HasMore = hasMore
		return resp, nil
	}

	// "all" federated mode
	var activeOrder []string
	if cleanQuery == "" {
		activeOrder = []string{"skinmc", "ncs", "crafty", "mcskins", "mskins", "mineskin"}
	} else {
		activeOrder = []string{"skinmc", "ncs", "mcskins", "mskins", "mineskin"}
	}

	type provResult struct {
		items   []models.OnlineSkinItem
		hasMore bool
		err     error
	}
	results := make([]provResult, len(activeOrder))
	var wg sync.WaitGroup

	for i, key := range activeOrder {
		fn := providersByID[key]
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			pCtx, cancel := context.WithTimeout(ctx, perSiteTimeout)
			defer cancel()
			items, hasMore, err := fn(pCtx, cleanQuery, page)
			results[idx] = provResult{items: items, hasMore: hasMore, err: err}
		}()
	}

	var playerItem *models.OnlineSkinItem
	var playerErr error
	includePlayer := cleanQuery != "" &&
		cleanMode != "tag" &&
		page == 1 &&
		minecraftUsernameRe.MatchString(cleanQuery) &&
		!isGenericSkinThemeWord(cleanQuery)

	if includePlayer {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pCtx, cancel := context.WithTimeout(ctx, perSiteTimeout)
			defer cancel()
			playerItem, playerErr = lookupPlayerSkin(pCtx, cleanQuery)
		}()
	}

	wg.Wait()

	seen := make(map[string]bool, 64)
	if playerItem != nil {
		seen[skinDedupeKey(*playerItem)] = true
		resp.Skins = append(resp.Skins, *playerItem)
	}

	// Interleave results round-robin across providers so every site gets balanced visibility.
	anyMore := false
	allErrored := !includePlayer || playerErr != nil
	maxLen := 0
	for _, r := range results {
		if r.err == nil {
			allErrored = false
		}
		if r.hasMore {
			anyMore = true
		}
		if len(r.items) > maxLen {
			maxLen = len(r.items)
		}
	}

	for pos := 0; pos < maxLen; pos++ {
		for _, r := range results {
			if pos >= len(r.items) {
				continue
			}
			item := r.items[pos]
			k := skinDedupeKey(item)
			if seen[k] {
				continue
			}
			seen[k] = true
			resp.Skins = append(resp.Skins, item)
		}
	}
	resp.HasMore = anyMore

	if len(resp.Skins) == 0 && allErrored {
		var firstErr error
		for _, r := range results {
			if r.err != nil {
				firstErr = r.err
				break
			}
		}
		if firstErr == nil {
			firstErr = playerErr
		}
		return resp, fmt.Errorf(engine.Tr("çevrimiçi skin araması başarısız: %v", "online skin search failed: %v"), firstErr)
	}
	return resp, nil
}

func isAllowedLocalTestURL(u *url.URL, rawBase string) bool {
	if u.Host == "" {
		return false
	}
	baseParsed, err := url.Parse(strings.TrimSpace(rawBase))
	if err != nil || baseParsed.Host == "" {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, baseParsed.Host) &&
		(strings.HasPrefix(u.Host, "127.0.0.1:") || strings.HasPrefix(u.Host, "localhost:") || strings.HasPrefix(u.Host, "[::1]:"))
}

func validateAllowedSkinDownloadURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return fmt.Errorf("%s", engine.Tr("geçersiz skin indirme bağlantısı", "invalid skin download URL"))
	}
	host := strings.ToLower(u.Hostname())
	p := u.Path

	var allowedHost bool
	var isLocalTest bool
	switch {
	case host == "skinmc.net" && skinMCPathRe.MatchString(p):
		allowedHost = true
	case isAllowedLocalTestURL(u, skinMCBaseURL) && skinMCPathRe.MatchString(p):
		allowedHost, isLocalTest = true, true
	case host == "needcoolershoes.com" && ncsPathRe.MatchString(p):
		allowedHost = true
	case isAllowedLocalTestURL(u, needCoolerShoesBaseURL) && ncsPathRe.MatchString(p):
		allowedHost, isLocalTest = true, true
	case host == "mcskins.top" && mcSkinsPathRe.MatchString(p):
		allowedHost = true
	case isAllowedLocalTestURL(u, mcSkinsTopBaseURL) && mcSkinsPathRe.MatchString(p):
		allowedHost, isLocalTest = true, true
	case host == "mskins.net" && mSkinsPathRe.MatchString(p):
		allowedHost = true
	case isAllowedLocalTestURL(u, mSkinsBaseURL) && mSkinsPathRe.MatchString(p):
		allowedHost, isLocalTest = true, true
	case host == "textures.minecraft.net" && mojangPathRe.MatchString(p):
		allowedHost = true
	case isAllowedLocalTestURL(u, mojangTextureBaseURL) && mojangPathRe.MatchString(p):
		allowedHost, isLocalTest = true, true
	}

	if !allowedHost {
		return fmt.Errorf("%s", engine.Tr("izin verilmeyen skin indirme kaynağı", "disallowed skin download host or path"))
	}
	if u.Scheme != "https" && !isLocalTest {
		return fmt.Errorf("%s", engine.Tr("yalnızca HTTPS skin indirmelerine izin verilir", "only HTTPS skin downloads are permitted"))
	}
	return nil
}

// DownloadMojangTexturePNG securely downloads raw skin PNG bytes from Mojang's official texture host using a validated hex hash.
func DownloadMojangTexturePNG(ctx context.Context, textureHash string) ([]byte, error) {
	cleanHash := ExtractTextureHash(textureHash)
	if cleanHash == "" {
		return nil, fmt.Errorf("%s", engine.Tr("geçersiz skin doku hash değeri", "invalid skin texture hash"))
	}
	targetURL := strings.TrimRight(mojangTextureBaseURL, "/") + "/" + cleanHash
	return downloadSkinPNGFromValidatedURL(ctx, targetURL)
}

// DownloadOnlineSkinPNG downloads skin PNG bytes from either a Mojang texture hash or a strictly allowlisted skin catalog URL.
func DownloadOnlineSkinPNG(ctx context.Context, textureHash, downloadURL string) ([]byte, error) {
	if cleanHash := ExtractTextureHash(textureHash); cleanHash != "" {
		return DownloadMojangTexturePNG(ctx, cleanHash)
	}
	cleanURL := strings.TrimSpace(downloadURL)
	if cleanURL == "" {
		return nil, fmt.Errorf("%s", engine.Tr("geçersiz skin doku hash değeri veya indirme bağlantısı", "missing skin texture hash and download URL"))
	}
	if err := validateAllowedSkinDownloadURL(cleanURL); err != nil {
		return nil, err
	}
	return downloadSkinPNGFromValidatedURL(ctx, cleanURL)
}

func downloadSkinPNGFromValidatedURL(ctx context.Context, targetURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", skinBrowserUserAgent)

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
