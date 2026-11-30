package addons

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

var (
	hangarAPIBase     = "https://hangar.papermc.io/api/v1"
	spigetAPIBase     = "https://api.spiget.org/v2"
	curseforgeAPIBase = "https://api.curseforge.com/v1"
	githubAPIBase     = "https://api.github.com"

	storeTransport = &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	storeHTTPClient     = &http.Client{Timeout: 30 * time.Second, Transport: storeTransport}
	storeDownloadClient = &http.Client{Timeout: 5 * time.Minute, Transport: storeTransport}

	githubReleasePathRe = regexp.MustCompile(`^/([^/]+)/([^/]+?)(?:\.git)?(?:/releases(?:/(latest|tag/([^/]+)))?)?/?$`)
)

const sekaiUserAgent = "SekaiLab-MC/0.1.0 (https://github.com/mkkurisu/SekaiLab_MC)"

// SearchAddons dispatches addon searches across Modrinth, Hangar (PaperMC), Spiget (SpigotMC), and CurseForge.
func SearchAddons(
	ctx context.Context,
	source string,
	curseforgeKey string,
	query string,
	projectType string,
	loader string,
	mcVersion string,
	limit int,
) (models.ModrinthSearchResult, error) {
	if limit <= 0 || limit > 40 {
		limit = 20
	}
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "", "modrinth":
		res, err := SearchModrinth(ctx, query, projectType, loader, mcVersion, limit)
		if err == nil {
			for i := range res.Hits {
				res.Hits[i].Source = "modrinth"
				if res.Hits[i].Slug != "" {
					pt := res.Hits[i].ProjectType
					if pt == "" {
						pt = "mod"
					}
					res.Hits[i].PageURL = fmt.Sprintf("https://modrinth.com/%s/%s", pt, res.Hits[i].Slug)
				}
			}
		}
		return res, err
	case "hangar":
		return SearchHangar(ctx, query, mcVersion, limit)
	case "spiget", "spigot":
		return SearchSpiget(ctx, query, limit)
	case "curseforge":
		return SearchCurseForge(ctx, curseforgeKey, query, projectType, loader, mcVersion, limit)
	default:
		return models.ModrinthSearchResult{}, fmt.Errorf("desteklenmeyen magaza kaynagi: %s", source)
	}
}

// SearchHangar searches PaperMC Hangar v1 projects.
func SearchHangar(ctx context.Context, query, mcVersion string, limit int) (models.ModrinthSearchResult, error) {
	if limit <= 0 || limit > 25 {
		limit = 20
	}
	mcVer := strings.TrimSpace(EffectiveMCVersion(models.EnginePaper, mcVersion))
	fetch := func(withVer bool) (models.ModrinthSearchResult, error) {
		params := url.Values{}
		params.Set("platform", "PAPER")
		params.Set("sort", "-downloads")
		params.Set("limit", strconv.Itoa(limit))
		if strings.TrimSpace(query) != "" {
			params.Set("q", strings.TrimSpace(query))
		}
		if withVer && mcVer != "" && !strings.EqualFold(mcVer, "latest") {
			params.Set("version", mcVer)
		}
		u := strings.TrimRight(hangarAPIBase, "/") + "/projects?" + params.Encode()
		var raw struct {
			Pagination struct {
				Count  int `json:"count"`
				Limit  int `json:"limit"`
				Offset int `json:"offset"`
			} `json:"pagination"`
			Result []struct {
				Name      string `json:"name"`
				Namespace struct {
					Owner string `json:"owner"`
					Slug  string `json:"slug"`
				} `json:"namespace"`
				Stats struct {
					Downloads int `json:"downloads"`
				} `json:"stats"`
				Category           string              `json:"category"`
				Description        string              `json:"description"`
				AvatarURL          string              `json:"avatarUrl"`
				SupportedPlatforms map[string][]string `json:"supportedPlatforms"`
			} `json:"result"`
		}
		if err := getStoreJSON(ctx, u, nil, &raw); err != nil {
			return models.ModrinthSearchResult{}, err
		}
		hits := make([]models.ModrinthHit, 0, len(raw.Result))
		for _, p := range raw.Result {
			ref := p.Namespace.Owner + "/" + p.Namespace.Slug
			hits = append(hits, models.ModrinthHit{
				ProjectID:   ref,
				Slug:        p.Namespace.Slug,
				Title:       p.Name,
				Description: p.Description,
				Categories:  []string{p.Category},
				ProjectType: "plugin",
				Downloads:   p.Stats.Downloads,
				IconURL:     p.AvatarURL,
				Author:      p.Namespace.Owner,
				Versions:    p.SupportedPlatforms["PAPER"],
				Source:      "hangar",
				PageURL:     "https://hangar.papermc.io/" + ref,
			})
		}
		return models.ModrinthSearchResult{
			Hits:      hits,
			Offset:    raw.Pagination.Offset,
			Limit:     raw.Pagination.Limit,
			TotalHits: raw.Pagination.Count,
		}, nil
	}

	res, err := fetch(true)
	if (err != nil || len(res.Hits) == 0) && mcVer != "" && !strings.EqualFold(mcVer, "latest") {
		if fallback, fbErr := fetch(false); fbErr == nil {
			return fallback, nil
		}
	}
	return res, err
}

type hangarDownloadTarget struct {
	FileInfo *struct {
		Name string `json:"name"`
	} `json:"fileInfo"`
	ExternalURL *string `json:"externalUrl"`
	DownloadURL *string `json:"downloadUrl"`
}

type hangarVersionEntry struct {
	Name                 string                          `json:"name"`
	ReviewState          string                          `json:"reviewState"`
	Downloads            map[string]hangarDownloadTarget `json:"downloads"`
	PlatformDependencies map[string][]string             `json:"platformDependencies"`
}

// InstallHangarProject installs the best matching Paper plugin build from PaperMC Hangar.
func InstallHangarProject(ctx context.Context, inst models.ServerInstance, projectRef, targetKind string) (models.AddonInstallResult, error) {
	var res models.AddonInstallResult
	if inst.Engine != models.EnginePaper && inst.Engine != models.EnginePurpur {
		return res, fmt.Errorf("Hangar yalnizca Paper/Purpur sunucularini destekler")
	}
	owner, slug, ok := strings.Cut(strings.TrimSpace(projectRef), "/")
	if !ok || owner == "" || slug == "" {
		return res, fmt.Errorf("gecersiz Hangar proje kimligi (sahip/slug bekleniyor)")
	}

	u := fmt.Sprintf("%s/projects/%s/%s/versions?platform=PAPER&limit=25",
		strings.TrimRight(hangarAPIBase, "/"), url.PathEscape(owner), url.PathEscape(slug))
	var list struct {
		Result []hangarVersionEntry `json:"result"`
	}
	if err := getStoreJSON(ctx, u, nil, &list); err != nil {
		return res, err
	}
	if len(list.Result) == 0 {
		return res, fmt.Errorf("Hangar projesinde Paper surumu bulunamadi")
	}

	mcVer := EffectiveMCVersion(inst.Engine, inst.MCVersion)
	series := mcVersionSeriesPrefix(mcVer)
	exactAny := mcVer == "" || strings.EqualFold(mcVer, "latest")

	var best *hangarVersionEntry
	bestTier := 99
	for i := range list.Result {
		v := &list.Result[i]
		dl, hasPaper := v.Downloads["PAPER"]
		if !hasPaper {
			continue
		}
		hasURL := (dl.DownloadURL != nil && *dl.DownloadURL != "") || (dl.ExternalURL != nil && *dl.ExternalURL != "")
		if !hasURL {
			continue
		}
		tier := 3
		if exactAny {
			tier = 0
		} else {
			for _, pv := range v.PlatformDependencies["PAPER"] {
				if strings.EqualFold(strings.TrimSpace(pv), mcVer) {
					tier = 0
					break
				}
				if series != "" && sameMCSeries(pv, mcVer, series) && tier > 1 {
					tier = 1
				}
			}
		}
		if tier < bestTier {
			best = v
			bestTier = tier
			if tier == 0 {
				break
			}
		}
	}
	if best == nil {
		return res, fmt.Errorf("Hangar uzerinde indirilebilir Paper dosyasi bulunamadi")
	}

	paperDL := best.Downloads["PAPER"]
	if (paperDL.DownloadURL == nil || strings.TrimSpace(*paperDL.DownloadURL) == "") &&
		paperDL.ExternalURL != nil && strings.TrimSpace(*paperDL.ExternalURL) != "" {
		return InstallAddonFromURL(ctx, inst, *paperDL.ExternalURL, "plugin")
	}
	dlURL := strings.TrimSpace(*paperDL.DownloadURL)
	if strings.HasPrefix(dlURL, "/") {
		if parsed, pErr := url.Parse(hangarAPIBase); pErr == nil {
			dlURL = parsed.Scheme + "://" + parsed.Host + dlURL
		}
	}
	fileName := sanitizePluginJarName(slug+"-"+best.Name, ".jar")
	if paperDL.FileInfo != nil && strings.TrimSpace(paperDL.FileInfo.Name) != "" {
		fileName = filepath.Base(strings.TrimSpace(paperDL.FileInfo.Name))
	}

	destDir := TargetDirForAddonKind(inst, "plugin")
	destPath := filepath.Join(destDir, fileName)
	if err := downloadStoreFile(ctx, dlURL, destPath, nil); err != nil {
		return res, err
	}
	return ResolveUploadedAddonDependencies(ctx, inst, destPath, "plugin"), nil
}

type spigetResource struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Tag      string `json:"tag"`
	External bool   `json:"external"`
	Premium  bool   `json:"premium"`
	File     struct {
		Type        string `json:"type"`
		ExternalURL string `json:"externalUrl"`
	} `json:"file"`
	Icon struct {
		URL string `json:"url"`
	} `json:"icon"`
	TestedVersions []string `json:"testedVersions"`
	Downloads      int      `json:"downloads"`
	Author         struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"author"`
}

// SearchSpiget queries SpigotMC public free resources via the Spiget v2 REST API.
func SearchSpiget(ctx context.Context, query string, limit int) (models.ModrinthSearchResult, error) {
	if limit <= 0 || limit > 25 {
		limit = 20
	}
	fields := "id,name,tag,downloads,external,premium,file,icon.url,testedVersions,version,author"
	q := strings.TrimSpace(query)
	var u string
	if q == "" {
		u = fmt.Sprintf("%s/resources?size=%d&sort=-downloads&fields=%s",
			strings.TrimRight(spigetAPIBase, "/"), limit, url.QueryEscape(fields))
	} else {
		u = fmt.Sprintf("%s/search/resources/%s?size=%d&sort=-downloads&fields=%s",
			strings.TrimRight(spigetAPIBase, "/"), url.PathEscape(q), limit, url.QueryEscape(fields))
	}

	var raw []spigetResource
	if err := getStoreJSON(ctx, u, nil, &raw); err != nil {
		return models.ModrinthSearchResult{}, err
	}

	hits := make([]models.ModrinthHit, 0, len(raw))
	for _, r := range raw {
		if r.Premium || r.ID <= 0 {
			continue
		}
		iconURL := strings.TrimSpace(r.Icon.URL)
		if iconURL != "" && !strings.HasPrefix(iconURL, "http") {
			iconURL = "https://www.spigotmc.org/" + strings.TrimLeft(iconURL, "/")
		}
		author := strings.TrimSpace(r.Author.Name)
		if author == "" {
			author = "SpigotMC"
		}
		hits = append(hits, models.ModrinthHit{
			ProjectID:   strconv.Itoa(r.ID),
			Slug:        strconv.Itoa(r.ID),
			Title:       html.UnescapeString(strings.TrimSpace(r.Name)),
			Description: html.UnescapeString(strings.TrimSpace(r.Tag)),
			ProjectType: "plugin",
			Downloads:   r.Downloads,
			IconURL:     iconURL,
			Author:      author,
			Versions:    r.TestedVersions,
			Source:      "spiget",
			PageURL:     fmt.Sprintf("https://www.spigotmc.org/resources/%d/", r.ID),
			DownloadURL: strings.TrimSpace(r.File.ExternalURL),
			External:    r.External,
		})
	}
	return models.ModrinthSearchResult{
		Hits:      hits,
		Limit:     limit,
		TotalHits: len(hits),
	}, nil
}

// InstallSpigetResource downloads a free SpigotMC plugin (directly or via external GitHub release URL).
func InstallSpigetResource(ctx context.Context, inst models.ServerInstance, resourceID, targetKind string) (models.AddonInstallResult, error) {
	var res models.AddonInstallResult
	if inst.Engine != models.EnginePaper && inst.Engine != models.EnginePurpur {
		return res, fmt.Errorf("SpigotMC (Spiget) yalnizca Paper/Purpur sunucularini destekler")
	}
	cleanID := strings.TrimSpace(resourceID)
	if cleanID == "" {
		return res, fmt.Errorf("gecersiz SpigotMC eklenti ID")
	}

	metaURL := fmt.Sprintf("%s/resources/%s", strings.TrimRight(spigetAPIBase, "/"), url.PathEscape(cleanID))
	var item spigetResource
	if err := getStoreJSON(ctx, metaURL, nil, &item); err != nil {
		return res, err
	}
	if item.Premium {
		return res, fmt.Errorf("'%s' ucretli bir SpigotMC eklentisidir; saticinin sayfasindan manuel yukleyin", item.Name)
	}
	if item.External || strings.EqualFold(item.File.Type, "external") {
		if ext := strings.TrimSpace(item.File.ExternalURL); ext != "" {
			return InstallAddonFromURL(ctx, inst, ext, "plugin")
		}
		return res, fmt.Errorf("'%s' harici indirme baglantisi kullaniyor; lutfen .jar dosyasini manuel yukleyin", item.Name)
	}

	ext := strings.TrimSpace(item.File.Type)
	if ext == "" || ext == "external" {
		ext = ".jar"
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	fileName := sanitizePluginJarName(item.Name+"-"+cleanID, ext)
	destPath := filepath.Join(TargetDirForAddonKind(inst, "plugin"), fileName)
	dlURL := fmt.Sprintf("%s/resources/%s/download", strings.TrimRight(spigetAPIBase, "/"), url.PathEscape(cleanID))
	if err := downloadStoreFile(ctx, dlURL, destPath, nil); err != nil {
		return res, err
	}
	return ResolveUploadedAddonDependencies(ctx, inst, destPath, "plugin"), nil
}

// SearchCurseForge searches the official CurseForge Core v1 API using a user-supplied x-api-key.
func SearchCurseForge(
	ctx context.Context,
	apiKey string,
	query string,
	projectType string,
	loader string,
	mcVersion string,
	limit int,
) (models.ModrinthSearchResult, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return models.ModrinthSearchResult{}, fmt.Errorf("CurseForge aramasi icin Ayarlar > Uygulama Ayarlari icinden ucretsiz CurseForge API Anahtari girin (console.curseforge.com)")
	}
	if limit <= 0 || limit > 25 {
		limit = 20
	}

	params := url.Values{}
	params.Set("gameId", "432") // Minecraft
	params.Set("sortField", "2")
	params.Set("sortOrder", "desc")
	params.Set("pageSize", strconv.Itoa(limit))
	if strings.TrimSpace(query) != "" {
		params.Set("searchFilter", strings.TrimSpace(query))
	}
	switch strings.ToLower(strings.TrimSpace(projectType)) {
	case "plugin":
		params.Set("classId", "5")
	case "datapack":
		params.Set("classId", "6945")
	default:
		params.Set("classId", "6")
	}
	if ml := curseforgeModLoaderID(loader); ml > 0 {
		params.Set("modLoaderType", strconv.Itoa(ml))
	}
	if v := strings.TrimSpace(mcVersion); v != "" && !strings.EqualFold(v, "latest") {
		params.Set("gameVersion", EffectiveMCVersion(models.EngineType(loader), v))
	}

	u := strings.TrimRight(curseforgeAPIBase, "/") + "/mods/search?" + params.Encode()
	var raw struct {
		Data []struct {
			ID            int    `json:"id"`
			Name          string `json:"name"`
			Slug          string `json:"slug"`
			Summary       string `json:"summary"`
			DownloadCount int    `json:"downloadCount"`
			Links         struct {
				WebsiteURL string `json:"websiteUrl"`
			} `json:"links"`
			Logo struct {
				ThumbnailURL string `json:"thumbnailUrl"`
				URL          string `json:"url"`
			} `json:"logo"`
			Authors []struct {
				Name string `json:"name"`
			} `json:"authors"`
			LatestFilesIndexes []struct {
				GameVersion string `json:"gameVersion"`
			} `json:"latestFilesIndexes"`
		} `json:"data"`
		Pagination struct {
			ResultCount int `json:"resultCount"`
			TotalCount  int `json:"totalCount"`
		} `json:"pagination"`
	}
	headers := map[string]string{"x-api-key": key}
	if err := getStoreJSON(ctx, u, headers, &raw); err != nil {
		return models.ModrinthSearchResult{}, err
	}

	hits := make([]models.ModrinthHit, 0, len(raw.Data))
	for _, m := range raw.Data {
		author := "CurseForge"
		if len(m.Authors) > 0 && strings.TrimSpace(m.Authors[0].Name) != "" {
			author = m.Authors[0].Name
		}
		icon := strings.TrimSpace(m.Logo.ThumbnailURL)
		if icon == "" {
			icon = strings.TrimSpace(m.Logo.URL)
		}
		var vers []string
		for _, idx := range m.LatestFilesIndexes {
			if idx.GameVersion != "" {
				vers = appendUnique(vers, idx.GameVersion)
			}
		}
		pt := strings.ToLower(strings.TrimSpace(projectType))
		if pt == "" {
			pt = "mod"
		}
		hits = append(hits, models.ModrinthHit{
			ProjectID:   strconv.Itoa(m.ID),
			Slug:        m.Slug,
			Title:       m.Name,
			Description: m.Summary,
			ProjectType: pt,
			Downloads:   m.DownloadCount,
			IconURL:     icon,
			Author:      author,
			Versions:    vers,
			Source:      "curseforge",
			PageURL:     m.Links.WebsiteURL,
		})
	}
	return models.ModrinthSearchResult{
		Hits:      hits,
		Limit:     limit,
		TotalHits: raw.Pagination.TotalCount,
	}, nil
}

type curseforgeFileEntry struct {
	ID           int      `json:"id"`
	DisplayName  string   `json:"displayName"`
	FileName     string   `json:"fileName"`
	ReleaseType  int      `json:"releaseType"` // 1=Release, 2=Beta, 3=Alpha
	DownloadURL  string   `json:"downloadUrl"`
	GameVersions []string `json:"gameVersions"`
}

// InstallCurseForgeMod installs the best compatible CurseForge file for the server's engine and version.
func InstallCurseForgeMod(ctx context.Context, apiKey string, inst models.ServerInstance, modID, targetKind string) (models.AddonInstallResult, error) {
	var res models.AddonInstallResult
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return res, fmt.Errorf("CurseForge kurulumu icin Ayarlar > Uygulama Ayarlari icinden CurseForge API Anahtari girin")
	}
	if inst.Engine == models.EngineBDS || inst.Engine == models.EnginePowerNukkitX {
		return res, fmt.Errorf("CurseForge Java dosyalari %s ile uyumlu degildir", inst.Engine)
	}
	cleanID := strings.TrimSpace(modID)
	normalizedKind := normalizeTargetKind(inst.Engine, targetKind)
	mcVer := EffectiveMCVersion(inst.Engine, inst.MCVersion)
	mlID := curseforgeModLoaderID(string(inst.Engine))
	headers := map[string]string{"x-api-key": key}

	fetchFiles := func(withVer bool) ([]curseforgeFileEntry, error) {
		params := url.Values{}
		params.Set("pageSize", "25")
		if mlID > 0 && normalizedKind == "mod" {
			params.Set("modLoaderType", strconv.Itoa(mlID))
		}
		if withVer && mcVer != "" && !strings.EqualFold(mcVer, "latest") {
			params.Set("gameVersion", mcVer)
		}
		u := fmt.Sprintf("%s/mods/%s/files?%s", strings.TrimRight(curseforgeAPIBase, "/"), url.PathEscape(cleanID), params.Encode())
		var resp struct {
			Data []curseforgeFileEntry `json:"data"`
		}
		if err := getStoreJSON(ctx, u, headers, &resp); err != nil {
			return nil, err
		}
		return resp.Data, nil
	}

	files, err := fetchFiles(true)
	if err == nil && len(files) == 0 {
		files, err = fetchFiles(false)
	}
	if err != nil {
		return res, err
	}
	if len(files) == 0 {
		return res, fmt.Errorf("CurseForge projesi icin uyumlu dosya bulunamadi")
	}

	series := mcVersionSeriesPrefix(mcVer)
	exactAny := mcVer == "" || strings.EqualFold(mcVer, "latest")
	var best *curseforgeFileEntry
	bestScore := 999
	for i := range files {
		f := &files[i]
		relPenalty := f.ReleaseType
		if relPenalty < 1 || relPenalty > 3 {
			relPenalty = 3
		}
		verTier := 20
		if exactAny {
			verTier = 0
		} else {
			for _, gv := range f.GameVersions {
				if strings.EqualFold(strings.TrimSpace(gv), mcVer) {
					verTier = 0
					break
				}
				if series != "" && sameMCSeries(gv, mcVer, series) && verTier > 10 {
					verTier = 10
				}
			}
		}
		score := verTier + relPenalty
		if score < bestScore {
			best = f
			bestScore = score
		}
	}
	if best == nil {
		best = &files[0]
	}

	dlURL := strings.TrimSpace(best.DownloadURL)
	if dlURL == "" && best.ID > 0 && best.FileName != "" {
		dlURL = fmt.Sprintf("https://edge.forgecdn.net/files/%d/%d/%s",
			best.ID/1000, best.ID%1000, url.PathEscape(best.FileName))
	}
	if dlURL == "" {
		return res, fmt.Errorf("bu CurseForge dosyasinin ucuncu parti indirmesi kapali; tarayicidan indirip manuel yukleyin")
	}

	fileName := filepath.Base(strings.TrimSpace(best.FileName))
	if fileName == "" || fileName == "." {
		fileName = sanitizePluginJarName(cleanID+"-"+strconv.Itoa(best.ID), ".jar")
	}
	destDir := TargetDirForAddonKind(inst, normalizedKind)
	destPath := filepath.Join(destDir, fileName)
	if err := downloadStoreFile(ctx, dlURL, destPath, nil); err != nil {
		return res, err
	}
	return ResolveUploadedAddonDependencies(ctx, inst, destPath, normalizedKind), nil
}

// InstallAddonFromURL installs an addon from a GitHub repository/release page or direct download URL
// (.jar, .zip, .mcpack, .mcaddon) for any engine.
func InstallAddonFromURL(ctx context.Context, inst models.ServerInstance, rawURL, targetKind string) (models.AddonInstallResult, error) {
	var res models.AddonInstallResult
	cleanURL := strings.TrimSpace(rawURL)
	if cleanURL == "" {
		return res, fmt.Errorf("indirme baglantisi bos olamaz")
	}
	parsed, err := url.Parse(cleanURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return res, fmt.Errorf("gecersiz baglanti; https:// veya http:// ile baslayan adres girin")
	}

	dlURL := cleanURL
	suggestedName := filepath.Base(parsed.Path)
	hostLower := strings.ToLower(parsed.Host)
	if hostLower == "github.com" || hostLower == "www.github.com" {
		if m := githubReleasePathRe.FindStringSubmatch(parsed.Path); len(m) >= 3 && !strings.Contains(strings.ToLower(parsed.Path), "/releases/download/") {
			owner, repo, tag := m[1], m[2], ""
			if len(m) >= 5 {
				tag = m[4]
			}
			assetURL, assetName, rErr := resolveGitHubReleaseAsset(ctx, owner, repo, tag, inst.Engine, targetKind)
			if rErr != nil {
				return res, rErr
			}
			dlURL = assetURL
			suggestedName = assetName
		}
	}

	tmpDir, err := os.MkdirTemp("", "sekailab-urladdon-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmpDir)

	tmpDownload := filepath.Join(tmpDir, "download.bin")
	resolvedName, err := downloadStoreFileReturnName(ctx, dlURL, tmpDownload, nil)
	if err != nil {
		return res, err
	}
	fileName := pickResolvedAddonFilename(resolvedName, suggestedName, dlURL, inst.Engine, targetKind)
	lowerName := strings.ToLower(fileName)

	if strings.HasSuffix(lowerName, ".mcpack") || strings.HasSuffix(lowerName, ".mcaddon") {
		in, openErr := os.Open(tmpDownload)
		if openErr != nil {
			return res, openErr
		}
		defer in.Close()
		name, destPaths, effectiveKind, upErr := InstallUploadedAddonWithPath(inst, fileName, in, targetKind)
		if upErr != nil {
			return res, upErr
		}
		res.Installed = []string{name}
		for _, dp := range destPaths {
			depRes := ResolveUploadedAddonDependencies(ctx, inst, dp, effectiveKind)
			res.Dependencies = append(res.Dependencies, depRes.Dependencies...)
			res.MissingDependencies = append(res.MissingDependencies, depRes.MissingDependencies...)
			res.Warnings = append(res.Warnings, depRes.Warnings...)
		}
		return res, nil
	}

	if inst.Engine == models.EngineBDS {
		return res, fmt.Errorf("resmi Bedrock (BDS) yalnizca .mcpack veya .mcaddon baglantilarini destekler (bulunan: %s)", fileName)
	}
	if inst.Engine == models.EngineVanilla && strings.HasSuffix(lowerName, ".jar") {
		return res, fmt.Errorf("Vanilla sunucu .jar desteklemez; datapack (.zip) baglantisi verin")
	}

	effectiveKind := normalizeTargetKind(inst.Engine, targetKind)
	if strings.HasSuffix(lowerName, ".jar") && (effectiveKind == "" || effectiveKind == "datapack") {
		effectiveKind = normalizeTargetKind(inst.Engine, "")
	}
	destDir := TargetDirForAddonKind(inst, effectiveKind)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return res, err
	}
	destPath := filepath.Join(destDir, fileName)
	if err := copyFilePath(tmpDownload, destPath); err != nil {
		return res, err
	}
	return ResolveUploadedAddonDependencies(ctx, inst, destPath, effectiveKind), nil
}

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func resolveGitHubReleaseAsset(ctx context.Context, owner, repo, tag string, eng models.EngineType, targetKind string) (string, string, error) {
	base := strings.TrimRight(githubAPIBase, "/")
	apiURL := fmt.Sprintf("%s/repos/%s/%s/releases/latest", base, url.PathEscape(owner), url.PathEscape(repo))
	if tag != "" {
		apiURL = fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s", base, url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(tag))
	}
	var rel struct {
		TagName string               `json:"tag_name"`
		Assets  []githubReleaseAsset `json:"assets"`
	}
	if err := getStoreJSON(ctx, apiURL, map[string]string{"Accept": "application/vnd.github+json"}, &rel); err != nil {
		return "", "", fmt.Errorf("GitHub release alinamadi (%s/%s): %w", owner, repo, err)
	}
	asset, ok := selectBestGitHubReleaseAsset(rel.Assets, eng, targetKind)
	if !ok {
		return "", "", fmt.Errorf("GitHub surumunde %s motoruyla uyumlu dosya (.jar/.mcpack/.mcaddon/.zip) bulunamadi", eng)
	}
	return asset.BrowserDownloadURL, asset.Name, nil
}

func selectBestGitHubReleaseAsset(assets []githubReleaseAsset, eng models.EngineType, targetKind string) (githubReleaseAsset, bool) {
	var best githubReleaseAsset
	bestScore := -1
	normKind := strings.ToLower(strings.TrimSpace(targetKind))

	for _, a := range assets {
		name := strings.ToLower(strings.TrimSpace(a.Name))
		if name == "" || a.BrowserDownloadURL == "" {
			continue
		}
		if strings.HasSuffix(name, ".asc") ||
			strings.HasSuffix(name, ".sig") ||
			strings.HasSuffix(name, ".sha256") ||
			strings.HasSuffix(name, ".sha1") ||
			strings.HasSuffix(name, ".md5") ||
			strings.Contains(name, "-sources.") ||
			strings.Contains(name, "-javadoc.") ||
			strings.Contains(name, "-dev.") {
			continue
		}

		score := -1
		switch eng {
		case models.EngineBDS:
			if strings.HasSuffix(name, ".mcaddon") {
				score = 90
			} else if strings.HasSuffix(name, ".mcpack") {
				score = 85
			}
		case models.EnginePowerNukkitX:
			if strings.HasSuffix(name, ".jar") {
				score = 80
				if strings.Contains(name, "nukkit") || strings.Contains(name, "pnx") {
					score += 15
				}
			} else if strings.HasSuffix(name, ".mcaddon") || strings.HasSuffix(name, ".mcpack") {
				score = 70
			}
		case models.EngineVanilla:
			if strings.HasSuffix(name, ".zip") {
				score = 80
			}
		default:
			if normKind == "datapack" {
				if strings.HasSuffix(name, ".zip") {
					score = 80
				}
				break
			}
			if strings.HasSuffix(name, ".mcpack") || strings.HasSuffix(name, ".mcaddon") {
				score = 60
				break
			}
			if !strings.HasSuffix(name, ".jar") {
				break
			}
			score = 50
			switch eng {
			case models.EnginePaper, models.EnginePurpur:
				if strings.Contains(name, "paper") || strings.Contains(name, "spigot") || strings.Contains(name, "bukkit") {
					score += 40
				}
				if strings.Contains(name, "fabric") || strings.Contains(name, "neoforge") || strings.Contains(name, "forge") || strings.Contains(name, "velocity") || strings.Contains(name, "bungee") {
					score -= 30
				}
			case models.EngineFabric:
				if strings.Contains(name, "fabric") {
					score += 40
				}
				if strings.Contains(name, "neoforge") || strings.Contains(name, "forge") || strings.Contains(name, "spigot") || strings.Contains(name, "bukkit") {
					score -= 30
				}
			case models.EngineNeoForge:
				if strings.Contains(name, "neoforge") {
					score += 45
				} else if strings.Contains(name, "forge") && !strings.Contains(name, "curseforge") {
					score += 20
				}
				if strings.Contains(name, "fabric") || strings.Contains(name, "spigot") || strings.Contains(name, "bukkit") {
					score -= 30
				}
			}
			if strings.Contains(name, "-api.jar") || strings.Contains(name, "sources") {
				score -= 20
			}
		}

		if score > bestScore {
			best = a
			bestScore = score
		}
	}
	return best, bestScore > 0
}

func curseforgeModLoaderID(loader string) int {
	switch strings.ToLower(strings.TrimSpace(loader)) {
	case "fabric":
		return 4
	case "neoforge":
		return 6
	case "forge":
		return 1
	default:
		return 0
	}
}

func getStoreJSON(ctx context.Context, u string, headers map[string]string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", sekaiUserAgent)
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := storeHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(target)
}

func downloadStoreFile(ctx context.Context, rawURL, destPath string, headers map[string]string) error {
	_, err := downloadStoreFileReturnName(ctx, rawURL, destPath, headers)
	return err
}

func downloadStoreFileReturnName(ctx context.Context, rawURL, destPath string, headers map[string]string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", sekaiUserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := storeDownloadClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("indirme hatasi HTTP %d", resp.StatusCode)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/html") {
		return "", fmt.Errorf("uzak sunucu dosya yerine web sayfasi dondurdu (Cloudflare/harici sayfa olabilir); dosyayi tarayicidan indirip yukleyin")
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", err
	}
	tmp := destPath + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return "", err
	}

	var sniff [256]byte
	n, _ := io.ReadFull(resp.Body, sniff[:])
	headBytes := sniff[:n]
	headTrimmed := strings.ToLower(strings.TrimSpace(string(bytes.TrimPrefix(headBytes, []byte("\xEF\xBB\xBF")))))
	if strings.HasPrefix(headTrimmed, "<!doctype") || strings.HasPrefix(headTrimmed, "<html") {
		out.Close()
		_ = os.Remove(tmp)
		return "", fmt.Errorf("baglanti dogrudan dosya vermiyor (HTML sayfasi dondu); dosyayi tarayicidan indirip yukleyin")
	}

	if n > 0 {
		if _, err := out.Write(headBytes); err != nil {
			out.Close()
			_ = os.Remove(tmp)
			return "", err
		}
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(destPath)
		if err2 := os.Rename(tmp, destPath); err2 != nil {
			return "", err2
		}
	}

	cdName := parseContentDispositionFilename(resp.Header.Get("Content-Disposition"))
	if cdName == "" && resp.Request != nil && resp.Request.URL != nil {
		cdName = path.Base(resp.Request.URL.Path)
	}
	return cdName, nil
}

func parseContentDispositionFilename(header string) string {
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		lower := strings.ToLower(part)
		if strings.HasPrefix(lower, "filename=") {
			val := strings.TrimSpace(part[len("filename="):])
			return filepath.Base(strings.Trim(val, `"'`))
		}
		if strings.HasPrefix(lower, "filename*=") {
			val := strings.TrimSpace(part[len("filename*="):])
			if idx := strings.Index(val, "''"); idx >= 0 {
				if dec, err := url.PathUnescape(val[idx+2:]); err == nil {
					return filepath.Base(dec)
				}
			}
		}
	}
	return ""
}

func pickResolvedAddonFilename(cdName, suggestedName, rawURL string, eng models.EngineType, targetKind string) string {
	for _, cand := range []string{cdName, suggestedName} {
		clean := filepath.Base(strings.TrimSpace(cand))
		if clean == "" || clean == "." || clean == "/" || clean == "download" || clean == "latest" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(clean))
		if ext == ".jar" || ext == ".zip" || ext == ".mcpack" || ext == ".mcaddon" {
			return clean
		}
	}
	base := "addon"
	if parsed, err := url.Parse(rawURL); err == nil {
		p := filepath.Base(parsed.Path)
		if p != "" && p != "." && p != "/" && p != "download" && p != "latest" {
			base = sanitizePluginJarName(strings.TrimSuffix(p, filepath.Ext(p)), "")
		}
	}
	if eng == models.EngineBDS {
		return base + ".mcpack"
	}
	if eng == models.EngineVanilla || strings.EqualFold(targetKind, "datapack") {
		return base + ".zip"
	}
	return base + ".jar"
}

func sanitizePluginJarName(base, ext string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, strings.TrimSpace(base))
	clean = strings.Trim(clean, "-.")
	if clean == "" {
		clean = "addon"
	}
	if ext != "" && !strings.HasSuffix(strings.ToLower(clean), strings.ToLower(ext)) {
		clean += ext
	}
	return clean
}
