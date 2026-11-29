package engine

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

var (
	catalogClient   = &http.Client{Timeout: 45 * time.Second}
	downloadClient  = &http.Client{Timeout: 10 * time.Minute}
	geyserAPIBase   = "https://download.geysermc.org"
	modrinthAPIBase = "https://api.modrinth.com"
)

const managedManifestFile = ".sekailab-managed.json"

type ManagedPackageEntry struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Version   string    `json:"version"`
	Filename  string    `json:"filename"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ManagedPackageManifest struct {
	LastCheckedAt time.Time                      `json:"lastCheckedAt"`
	Packages      map[string]ManagedPackageEntry `json:"packages"`
}

func ListEngineDescriptors() []models.EngineDescriptor {
	return []models.EngineDescriptor{
		{
			ID:                 models.EnginePaper,
			Name:               "Paper (Java + Cross-Play)",
			Edition:            "java",
			SupportsPlugins:    true,
			SupportsCrossPlay:  true,
			SupportedOnAndroid: true,
			DescriptionTR:      "Yuksek performansli Spigot/Bukkit eklenti motoru. GeyserMC ile Bedrock (Telefon/Konsol) Cross-Play icin en ideal secimdir.",
			DescriptionEN:      "High-performance plugin server. Best choice for Java + Bedrock Cross-Play via GeyserMC.",
		},
		{
			ID:                 models.EnginePurpur,
			Name:               "Purpur (Java + Cross-Play)",
			Edition:            "java",
			SupportsPlugins:    true,
			SupportsCrossPlay:  true,
			SupportedOnAndroid: true,
			DescriptionTR:      "Paper tabanli, ekstra oyun ozellestirmeleri ve yuksek optimizasyon sunan eklenti motoru.",
			DescriptionEN:      "Paper fork with extra gameplay customization and performance tuning.",
		},
		{
			ID:                 models.EngineFabric,
			Name:               "Fabric (Modern Modlu Java)",
			Edition:            "java",
			SupportsMods:       true,
			SupportsCrossPlay:  true,
			SupportedOnAndroid: true,
			DescriptionTR:      "Hafif ve hizli mod yukleyici. Performans modlari, icerik modlari ve Geyser-Fabric destegi sunar.",
			DescriptionEN:      "Lightweight modern mod loader with Fabric Geyser Cross-Play support.",
		},
		{
			ID:                 models.EngineNeoForge,
			Name:               "NeoForge (Agir Modlu Java)",
			Edition:            "java",
			SupportsMods:       true,
			SupportsCrossPlay:  true,
			SupportedOnAndroid: true,
			DescriptionTR:      "Buyuk mod paketleri ve klasik Forge ekosistemi icin modern mod yukleyici.",
			DescriptionEN:      "Modern Forge continuation for large modpacks.",
		},
		{
			ID:                 models.EngineVanilla,
			Name:               "Vanilla (Resmi Java)",
			Edition:            "java",
			SupportedOnAndroid: true,
			DescriptionTR:      "Mojang tarafindan sunulan saf, degistirilmemis resmi Minecraft Java sunucusu.",
			DescriptionEN:      "Official unmodified Minecraft Java Edition server from Mojang.",
		},
		{
			ID:                 models.EngineBDS,
			Name:               "Bedrock Dedicated Server (Resmi BDS)",
			Edition:            "bedrock",
			SupportedOnAndroid: false,
			DescriptionTR:      "Windows ve Linux (x64) icin resmi Mojang Bedrock motoru. .mcpack / .mcaddon destekler.",
			DescriptionEN:      "Official Mojang Bedrock server for Windows & Linux x64 with native addon support.",
		},
		{
			ID:                 models.EnginePowerNukkitX,
			Name:               "PowerNukkitX (Bedrock Cross-Platform)",
			Edition:            "bedrock",
			SupportsPlugins:    true,
			SupportedOnAndroid: true,
			DescriptionTR:      "Java uzerinde calisan Bedrock sunucusu. Android ARM64 telefonlarda saf Bedrock sunucusu acmak icin desteklenir.",
			DescriptionEN:      "Java-powered Bedrock server engine that runs smoothly on Windows, Linux, and Android ARM64.",
		},
	}
}

func FetchVersions(ctx context.Context, eng models.EngineType) ([]string, error) {
	switch eng {
	case models.EnginePaper:
		var res struct {
			Versions map[string][]string `json:"versions"`
		}
		if err := getJSON(ctx, "https://fill.papermc.io/v3/projects/paper", &res); err != nil {
			return nil, err
		}
		return limitStrings(extractSortedPaperVersions(res.Versions), 40), nil

	case models.EnginePurpur:
		var res struct {
			Versions []string `json:"versions"`
		}
		if err := getJSON(ctx, "https://api.purpurmc.org/v2/purpur", &res); err != nil {
			return nil, err
		}
		reverseStrings(res.Versions)
		return limitStrings(res.Versions, 40), nil

	case models.EngineFabric:
		var res []struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		}
		if err := getJSON(ctx, "https://meta.fabricmc.net/v2/versions/game", &res); err != nil {
			return nil, err
		}
		out := make([]string, 0, 40)
		for _, v := range res {
			if v.Stable {
				out = append(out, v.Version)
			}
			if len(out) >= 40 {
				break
			}
		}
		return out, nil

	case models.EngineVanilla:
		var res struct {
			Versions []struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"versions"`
		}
		if err := getJSON(ctx, "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", &res); err != nil {
			return nil, err
		}
		out := make([]string, 0, 40)
		for _, v := range res.Versions {
			if v.Type == "release" {
				out = append(out, v.ID)
			}
			if len(out) >= 40 {
				break
			}
		}
		return out, nil

	case models.EngineNeoForge:
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
		resp, err := catalogClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("neoforge metadata HTTP %d", resp.StatusCode)
		}
		var meta struct {
			Versioning struct {
				Versions []string `xml:"versions>version"`
			} `xml:"versioning"`
		}
		if err := xml.NewDecoder(resp.Body).Decode(&meta); err != nil {
			return nil, err
		}
		out := make([]string, 0, 40)
		for i := len(meta.Versioning.Versions) - 1; i >= 0 && len(out) < 40; i-- {
			v := meta.Versioning.Versions[i]
			if !strings.Contains(v, "alpha") {
				out = append(out, v)
			}
		}
		return out, nil

	case models.EngineBDS:
		return []string{"latest"}, nil

	case models.EnginePowerNukkitX:
		var rels []struct {
			TagName string `json:"tag_name"`
		}
		if err := getJSON(ctx, "https://api.github.com/repos/PowerNukkitX/PowerNukkitX/releases?per_page=10", &rels); err == nil && len(rels) > 0 {
			out := make([]string, 0, len(rels))
			for _, r := range rels {
				if r.TagName != "" {
					out = append(out, r.TagName)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
		return []string{"latest"}, nil

	default:
		return nil, fmt.Errorf("unknown engine: %s", eng)
	}
}

func InstallEngineArtifacts(ctx context.Context, inst models.ServerInstance, javaPath string, progress func(string)) error {
	if err := os.MkdirAll(inst.Path, 0o755); err != nil {
		return err
	}
	if progress == nil {
		progress = func(string) {}
	}

	switch inst.Engine {
	case models.EnginePaper:
		if err := installPaper(ctx, inst.MCVersion, inst.Path, progress); err != nil {
			return err
		}
	case models.EnginePurpur:
		url := fmt.Sprintf("https://api.purpurmc.org/v2/purpur/%s/latest/download", inst.MCVersion)
		progress(Tr(fmt.Sprintf("Purpur %s indiriliyor...", inst.MCVersion), fmt.Sprintf("Downloading Purpur %s...", inst.MCVersion)))
		if err := downloadToFile(ctx, url, filepath.Join(inst.Path, "server.jar")); err != nil {
			return err
		}
	case models.EngineFabric:
		if err := installFabric(ctx, inst.MCVersion, inst.Path, progress); err != nil {
			return err
		}
	case models.EngineVanilla:
		if err := installVanilla(ctx, inst.MCVersion, inst.Path, progress); err != nil {
			return err
		}
	case models.EngineNeoForge:
		if err := installNeoForge(ctx, inst.MCVersion, inst.Path, javaPath, progress); err != nil {
			return err
		}
	case models.EngineBDS:
		if err := installBDS(ctx, inst.Path, progress); err != nil {
			return err
		}
	case models.EnginePowerNukkitX:
		if err := installPowerNukkitX(ctx, inst.MCVersion, inst.Path, progress); err != nil {
			return err
		}
	default:
		return fmt.Errorf("desteklenmeyen motor: %s", inst.Engine)
	}

	// Write EULA & default server.properties (including optional worldSeed)
	if err := ApplyInitialServerProperties(inst); err != nil {
		return err
	}

	if inst.CrossPlay.Enabled && inst.Engine != models.EngineBDS && inst.Engine != models.EnginePowerNukkitX && inst.Engine != models.EngineVanilla {
		if err := installCrossPlayPlugins(ctx, inst, progress); err != nil {
			return fmt.Errorf("cross-play kurulumu basarisiz: %w", err)
		}
	} else if inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur || inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
		if _, err := RefreshManagedPackages(ctx, inst, true, progress); err != nil {
			progress(Tr(fmt.Sprintf("Uyarı: Bazı otomatik paketler indirilemedi: %v", err), fmt.Sprintf("Warning: Some managed packages failed to download: %v", err)))
		}
	}

	if err := SyncServerSettings(inst); err != nil {
		return err
	}

	progress(Tr("Kurulum tamamlandı.", "Installation complete."))
	return nil
}

func installPaper(ctx context.Context, mcVersion, serverDir string, progress func(string)) error {
	progress(Tr(fmt.Sprintf("Paper %s sürüm bilgisi alınıyor...", mcVersion), fmt.Sprintf("Fetching Paper %s build info...", mcVersion)))
	var latest struct {
		ID        int `json:"id"`
		Downloads map[string]struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"downloads"`
	}
	u := fmt.Sprintf("https://fill.papermc.io/v3/projects/paper/versions/%s/builds/latest", mcVersion)
	if err := getJSON(ctx, u, &latest); err != nil {
		return err
	}
	dl := latest.Downloads["server:default"]
	if dl.URL == "" {
		for _, entry := range latest.Downloads {
			if entry.URL != "" {
				dl = entry
				break
			}
		}
	}
	if dl.URL == "" {
		return fmt.Errorf("Paper %s icin indirilebilir build bulunamadi", mcVersion)
	}
	progress(Tr(fmt.Sprintf("Paper #%d indiriliyor...", latest.ID), fmt.Sprintf("Downloading Paper #%d...", latest.ID)))
	return downloadToFile(ctx, dl.URL, filepath.Join(serverDir, "server.jar"))
}

func installFabric(ctx context.Context, mcVersion, serverDir string, progress func(string)) error {
	progress(Tr("Fabric loader ve installer sürümleri alınıyor...", "Fetching Fabric loader and installer versions..."))
	var loaders []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := getJSON(ctx, "https://meta.fabricmc.net/v2/versions/loader", &loaders); err != nil {
		return err
	}
	var installers []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := getJSON(ctx, "https://meta.fabricmc.net/v2/versions/installer", &installers); err != nil {
		return err
	}
	if len(loaders) == 0 || len(installers) == 0 {
		return fmt.Errorf("Fabric surum bilgisi bos")
	}
	loaderVer := loaders[0].Version
	for _, l := range loaders {
		if l.Stable {
			loaderVer = l.Version
			break
		}
	}
	instVer := installers[0].Version
	for _, i := range installers {
		if i.Stable {
			instVer = i.Version
			break
		}
	}
	dl := fmt.Sprintf("https://meta.fabricmc.net/v2/versions/loader/%s/%s/%s/server/jar", mcVersion, loaderVer, instVer)
	progress(Tr(fmt.Sprintf("Fabric %s (loader %s) indiriliyor...", mcVersion, loaderVer), fmt.Sprintf("Downloading Fabric %s (loader %s)...", mcVersion, loaderVer)))
	if err := downloadToFile(ctx, dl, filepath.Join(serverDir, "server.jar")); err != nil {
		return err
	}
	return nil
}

func installVanilla(ctx context.Context, mcVersion, serverDir string, progress func(string)) error {
	progress(Tr("Mojang sürüm manifesti alınıyor...", "Fetching Mojang version manifest..."))
	var manifest struct {
		Versions []struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"versions"`
	}
	if err := getJSON(ctx, "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json", &manifest); err != nil {
		return err
	}
	var verURL string
	for _, v := range manifest.Versions {
		if v.ID == mcVersion {
			verURL = v.URL
			break
		}
	}
	if verURL == "" {
		return fmt.Errorf("Vanilla %s bulunamadi", mcVersion)
	}
	var detail struct {
		Downloads struct {
			Server struct {
				URL string `json:"url"`
			} `json:"server"`
		} `json:"downloads"`
	}
	if err := getJSON(ctx, verURL, &detail); err != nil {
		return err
	}
	if detail.Downloads.Server.URL == "" {
		return fmt.Errorf("Vanilla %s server jar URL bulunamadi", mcVersion)
	}
	progress(Tr(fmt.Sprintf("Vanilla %s indiriliyor...", mcVersion), fmt.Sprintf("Downloading Vanilla %s...", mcVersion)))
	return downloadToFile(ctx, detail.Downloads.Server.URL, filepath.Join(serverDir, "server.jar"))
}

func installNeoForge(ctx context.Context, neoVersion, serverDir, javaPath string, progress func(string)) error {
	if javaPath == "" {
		return fmt.Errorf("NeoForge kurulumu icin Java 21 gerekli")
	}
	installerPath := filepath.Join(serverDir, "neoforge-installer.jar")
	dl := fmt.Sprintf("https://maven.neoforged.net/releases/net/neoforged/neoforge/%s/neoforge-%s-installer.jar", neoVersion, neoVersion)
	progress(Tr(fmt.Sprintf("NeoForge %s yükleyici indiriliyor...", neoVersion), fmt.Sprintf("Downloading NeoForge %s installer...", neoVersion)))
	if err := downloadToFile(ctx, dl, installerPath); err != nil {
		return err
	}
	defer os.Remove(installerPath)

	progress(Tr("NeoForge sunucu kütüphaneleri kuruluyor (biraz sürebilir)...", "Installing NeoForge server libraries (this may take a moment)..."))
	cmd := exec.CommandContext(ctx, javaPath, "-Dfile.encoding=UTF-8", "-jar", installerPath, "--installServer")
	cmd.Dir = serverDir
	if env := javaEnvForBinary(javaPath); len(env) > 0 {
		cmd.Env = env
	}
	configureCmdWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("NeoForge installer hatasi: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func installBDS(ctx context.Context, serverDir string, progress func(string)) error {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return fmt.Errorf("resmi BDS yalnizca Windows ve Linux x64 destekler")
	}
	if runtime.GOARCH != "amd64" {
		return fmt.Errorf("resmi BDS yalnizca x86_64/amd64 islemcilerde calisir (Android/ARM64 icin Paper+Geyser veya PowerNukkitX secin)")
	}
	progress(Tr("Resmi Bedrock Dedicated Server indirme linki alınıyor...", "Fetching official Bedrock Dedicated Server download link..."))
	var links struct {
		Result struct {
			Links []struct {
				DownloadType string `json:"downloadType"`
				DownloadURL  string `json:"downloadUrl"`
			} `json:"links"`
		} `json:"result"`
	}
	if err := getJSON(ctx, "https://net-secondary.web.minecraft-services.net/api/v1.0/download/links", &links); err != nil {
		return err
	}
	targetType := "serverBedrockWindows"
	if runtime.GOOS == "linux" {
		targetType = "serverBedrockLinux"
	}
	var dl string
	for _, l := range links.Result.Links {
		if l.DownloadType == targetType {
			dl = l.DownloadURL
			break
		}
	}
	if dl == "" {
		return fmt.Errorf("BDS indirme baglantisi alinamadi (%s)", targetType)
	}
	tmpZip := filepath.Join(serverDir, "bds-download.zip")
	progress(Tr("Bedrock Dedicated Server arşivi indiriliyor...", "Downloading Bedrock Dedicated Server archive..."))
	if err := downloadToFile(ctx, dl, tmpZip); err != nil {
		return err
	}
	defer os.Remove(tmpZip)

	progress(Tr("Bedrock Dedicated Server çıkartılıyor...", "Extracting Bedrock Dedicated Server..."))
	if err := extractZipSafe(tmpZip, serverDir); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		_ = os.Chmod(filepath.Join(serverDir, "bedrock_server"), 0o755)
	}
	return nil
}

func installPowerNukkitX(ctx context.Context, tag, serverDir string, progress func(string)) error {
	progress(Tr("PowerNukkitX sürümü aranıyor...", "Checking latest PowerNukkitX release..."))
	apiURL := "https://api.github.com/repos/PowerNukkitX/PowerNukkitX/releases/latest"
	if tag != "" && tag != "latest" {
		apiURL = fmt.Sprintf("https://api.github.com/repos/PowerNukkitX/PowerNukkitX/releases/tags/%s", tag)
	}
	var rel struct {
		Assets []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := getJSON(ctx, apiURL, &rel); err != nil {
		return err
	}
	var dl string
	for _, a := range rel.Assets {
		lower := strings.ToLower(a.Name)
		if strings.HasSuffix(lower, ".jar") && !strings.Contains(lower, "sources") && !strings.Contains(lower, "javadoc") {
			dl = a.BrowserDownloadURL
			if strings.Contains(lower, "shaded") {
				break
			}
		}
	}
	if dl == "" {
		return fmt.Errorf("PowerNukkitX jar varligi bulunamadi")
	}
	progress(Tr("PowerNukkitX indiriliyor...", "Downloading PowerNukkitX..."))
	return downloadToFile(ctx, dl, filepath.Join(serverDir, "server.jar"))
}

func effectiveCrossPlayMCVersion(eng models.EngineType, rawVer string) string {
	v := strings.TrimSpace(rawVer)
	if v == "" || strings.EqualFold(v, "latest") {
		return ""
	}
	if eng == models.EngineNeoForge {
		parts := strings.Split(v, ".")
		if len(parts) >= 2 && (parts[0] == "20" || parts[0] == "21") {
			if parts[1] == "0" {
				return "1." + parts[0]
			}
			return "1." + parts[0] + "." + parts[1]
		}
	}
	return v
}

func hasFabricAPIDependencyJar(modsDir string) bool {
	entries, err := os.ReadDir(modsDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasSuffix(name, ".jar") && (strings.Contains(name, "fabric-api") || strings.Contains(name, "fabric_api")) {
			return true
		}
	}
	return false
}

func loadManagedManifest(serverDir string) ManagedPackageManifest {
	m := ManagedPackageManifest{
		Packages: make(map[string]ManagedPackageEntry),
	}
	raw, err := os.ReadFile(filepath.Join(serverDir, managedManifestFile))
	if err != nil {
		raw, err = os.ReadFile(filepath.Join(serverDir, ".sekailink-managed.json"))
	}
	if err != nil {
		return m
	}
	_ = json.Unmarshal(raw, &m)
	if m.Packages == nil {
		m.Packages = make(map[string]ManagedPackageEntry)
	}
	return m
}

func saveManagedManifest(serverDir string, m ManagedPackageManifest) {
	if m.Packages == nil {
		m.Packages = make(map[string]ManagedPackageEntry)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(serverDir, managedManifestFile), b, 0o644)
}

func removeStaleManagedJars(destDir, keepFilename, prevFilename string, prefixes []string) {
	if prevFilename != "" && !strings.EqualFold(prevFilename, keepFilename) {
		_ = os.Remove(filepath.Join(destDir, prevFilename))
	}
	entries, err := os.ReadDir(destDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".jar") || strings.EqualFold(name, keepFilename) {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(lower, strings.ToLower(p)) {
				_ = os.Remove(filepath.Join(destDir, name))
				break
			}
		}
	}
}

func syncGeyserMCProject(ctx context.Context, project, platform, destDir string, prefixes []string, manifest *ManagedPackageManifest, force bool) (updated bool, verLabel string, err error) {
	base := strings.TrimRight(geyserAPIBase, "/")
	metaURL := fmt.Sprintf("%s/v2/projects/%s/versions/latest/builds/latest", base, url.PathEscape(project))
	var meta struct {
		Build   int    `json:"build"`
		Version string `json:"version"`
	}
	if err := getJSON(ctx, metaURL, &meta); err != nil {
		return false, "", err
	}
	verKey := fmt.Sprintf("%s#%d", strings.TrimSpace(meta.Version), meta.Build)
	if verKey == "#" || meta.Build <= 0 {
		verKey = fmt.Sprintf("build-%d", meta.Build)
	}

	targetName := fmt.Sprintf("Geyser-%s.jar", platform)
	if project == "floodgate" {
		targetName = fmt.Sprintf("floodgate-%s.jar", platform)
	}
	destPath := filepath.Join(destDir, targetName)
	prev, hasPrev := manifest.Packages[project]
	if !force && hasPrev && prev.Version == verKey {
		if prev.Filename != "" {
			if _, statErr := os.Stat(filepath.Join(destDir, prev.Filename)); statErr == nil {
				return false, verKey, nil
			}
		}
		if _, statErr := os.Stat(destPath); statErr == nil {
			return false, verKey, nil
		}
	}

	dlURL := fmt.Sprintf("%s/v2/projects/%s/versions/latest/builds/latest/downloads/%s", base, url.PathEscape(project), url.PathEscape(platform))
	if err := downloadToFile(ctx, dlURL, destPath); err != nil {
		return false, verKey, err
	}
	removeStaleManagedJars(destDir, targetName, prev.Filename, prefixes)
	manifest.Packages[project] = ManagedPackageEntry{
		ID:        project,
		Source:    "geysermc",
		Version:   verKey,
		Filename:  targetName,
		UpdatedAt: time.Now().UTC(),
	}
	return true, verKey, nil
}

func resolveModrinthLatestFile(ctx context.Context, slug, loader, mcVersion string) (versionID, verLabel, filename, dlURL string, err error) {
	var versions []models.ModrinthVersion
	params := url.Values{}
	if loader != "" {
		b, _ := json.Marshal([]string{loader})
		params.Set("loaders", string(b))
	}
	if mcVersion != "" && mcVersion != "latest" {
		b, _ := json.Marshal([]string{mcVersion})
		params.Set("game_versions", string(b))
	}
	u := fmt.Sprintf("%s/v2/project/%s/version?%s", strings.TrimRight(modrinthAPIBase, "/"), url.PathEscape(slug), params.Encode())
	if err := getJSON(ctx, u, &versions); err != nil {
		return "", "", "", "", err
	}
	if len(versions) == 0 {
		return "", "", "", "", fmt.Errorf("Modrinth %s icin uygun surum bulunamadi", slug)
	}
	chosen := versions[0]
	for _, v := range versions {
		if strings.EqualFold(v.VersionType, "release") {
			chosen = v
			break
		}
	}
	for _, f := range chosen.Files {
		if f.Primary || strings.HasSuffix(strings.ToLower(f.Filename), ".jar") {
			label := strings.TrimSpace(chosen.VersionNumber)
			if label == "" {
				label = chosen.ID
			}
			return chosen.ID, label, filepath.Base(f.Filename), f.URL, nil
		}
	}
	return "", "", "", "", fmt.Errorf("Modrinth %s icin indirilebilir jar dosyasi bulunamadi", slug)
}

func syncModrinthPackage(ctx context.Context, pkgID, slug, loader, mcVersion, destDir string, prefixes []string, manifest *ManagedPackageManifest, force bool) (updated bool, verLabel string, err error) {
	verID, verLabel, filename, dlURL, err := resolveModrinthLatestFile(ctx, slug, loader, mcVersion)
	if err != nil {
		return false, "", err
	}
	destPath := filepath.Join(destDir, filename)
	prev, hasPrev := manifest.Packages[pkgID]
	if !force && hasPrev && prev.Version == verID && prev.Filename != "" {
		if _, statErr := os.Stat(filepath.Join(destDir, prev.Filename)); statErr == nil {
			return false, verLabel, nil
		}
	}

	if err := downloadToFile(ctx, dlURL, destPath); err != nil {
		return false, verLabel, err
	}
	removeStaleManagedJars(destDir, filename, prev.Filename, prefixes)
	manifest.Packages[pkgID] = ManagedPackageEntry{
		ID:        pkgID,
		Source:    "modrinth",
		Version:   verID,
		Filename:  filename,
		UpdatedAt: time.Now().UTC(),
	}
	return true, verLabel, nil
}

// RefreshManagedPackages checks and updates Cross-Play / Fabric API / SkinsRestorer plugins & mods to their latest compatible versions.
func RefreshManagedPackages(ctx context.Context, inst models.ServerInstance, force bool, progress func(string)) (int, error) {
	if progress == nil {
		progress = func(string) {}
	}
	var platform, destDir string
	switch inst.Engine {
	case models.EnginePaper, models.EnginePurpur:
		platform = "spigot"
		destDir = filepath.Join(inst.Path, "plugins")
	case models.EngineFabric:
		platform = "fabric"
		destDir = filepath.Join(inst.Path, "mods")
	case models.EngineNeoForge:
		platform = "neoforge"
		destDir = filepath.Join(inst.Path, "mods")
	default:
		return 0, nil
	}

	needGeyser := inst.CrossPlay.Enabled
	needFloodgate := inst.CrossPlay.Enabled && inst.CrossPlay.Floodgate
	needVia := inst.CrossPlay.Enabled && inst.CrossPlay.ViaVersion && (inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur)
	needFabricAPI := inst.Engine == models.EngineFabric
	needSkins := inst.CustomSkinsAllowed() && (inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur || inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge)

	if !needGeyser && !needFloodgate && !needVia && !needFabricAPI && !needSkins {
		return 0, nil
	}

	manifest := loadManagedManifest(inst.Path)
	if !force && !manifest.LastCheckedAt.IsZero() && time.Since(manifest.LastCheckedAt) < 6*time.Hour {
		allPresent := len(manifest.Packages) > 0
		for _, entry := range manifest.Packages {
			if entry.Filename == "" {
				allPresent = false
				break
			}
			if _, err := os.Stat(filepath.Join(destDir, entry.Filename)); err != nil {
				allPresent = false
				break
			}
		}
		if allPresent {
			return 0, nil
		}
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, err
	}

	mcVer := effectiveCrossPlayMCVersion(inst.Engine, inst.MCVersion)
	updatedCount := 0
	var criticalErr error

	if needGeyser {
		progress(Tr("GeyserMC en güncel sürümü denetleniyor...", "Checking latest GeyserMC release..."))
		var (
			upd bool
			ver string
			err error
		)
		if inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur {
			upd, ver, err = syncGeyserMCProject(ctx, "geyser", "spigot", destDir, []string{"geyser-"}, &manifest, force)
			if err != nil {
				upd, ver, err = syncModrinthPackage(ctx, "geyser", "geyser", "paper", mcVer, destDir, []string{"geyser-"}, &manifest, force)
				if err != nil {
					upd, ver, err = syncModrinthPackage(ctx, "geyser", "geyser", "paper", "", destDir, []string{"geyser-"}, &manifest, force)
				}
			}
		} else {
			upd, ver, err = syncModrinthPackage(ctx, "geyser", "geyser", platform, mcVer, destDir, []string{"geyser-"}, &manifest, force)
			if err != nil {
				upd, ver, err = syncModrinthPackage(ctx, "geyser", "geyser", platform, "", destDir, []string{"geyser-"}, &manifest, force)
				if err != nil {
					upd, ver, err = syncGeyserMCProject(ctx, "geyser", platform, destDir, []string{"geyser-"}, &manifest, force)
				}
			}
		}
		if err != nil {
			criticalErr = err
		} else if upd {
			updatedCount++
			progress(Tr(fmt.Sprintf("GeyserMC güncellendi (%s)", ver), fmt.Sprintf("GeyserMC updated (%s)", ver)))
		}
	}

	if needFloodgate {
		progress(Tr("Floodgate en güncel sürümü denetleniyor...", "Checking latest Floodgate release..."))
		var (
			upd bool
			ver string
			err error
		)
		if inst.Engine == models.EnginePaper || inst.Engine == models.EnginePurpur {
			upd, ver, err = syncGeyserMCProject(ctx, "floodgate", "spigot", destDir, []string{"floodgate-"}, &manifest, force)
		} else {
			upd, ver, err = syncModrinthPackage(ctx, "floodgate", "floodgate", platform, mcVer, destDir, []string{"floodgate-"}, &manifest, force)
			if err != nil {
				upd, ver, err = syncModrinthPackage(ctx, "floodgate", "floodgate", platform, "", destDir, []string{"floodgate-"}, &manifest, force)
			}
		}
		if err != nil {
			progress(Tr(fmt.Sprintf("Uyarı: Floodgate denetlenemedi (%v).", err), fmt.Sprintf("Warning: Floodgate check failed (%v).", err)))
		} else if upd {
			updatedCount++
			progress(Tr(fmt.Sprintf("Floodgate güncellendi (%s)", ver), fmt.Sprintf("Floodgate updated (%s)", ver)))
		}
	}

	if needFabricAPI {
		progress(Tr(fmt.Sprintf("Fabric API (%s) en güncel sürümü denetleniyor...", firstNonEmpty(mcVer, inst.MCVersion)), fmt.Sprintf("Checking latest Fabric API (%s)...", firstNonEmpty(mcVer, inst.MCVersion))))
		upd, ver, err := syncModrinthPackage(ctx, "fabric-api", "fabric-api", "fabric", mcVer, destDir, []string{"fabric-api-", "fabric_api-"}, &manifest, force)
		if err != nil {
			progress(Tr(fmt.Sprintf("Uyarı: Fabric API güncellenemedi (%v).", err), fmt.Sprintf("Warning: Fabric API update failed (%v).", err)))
		} else if upd {
			updatedCount++
			progress(Tr(fmt.Sprintf("Fabric API güncellendi (%s)", ver), fmt.Sprintf("Fabric API updated (%s)", ver)))
		}
	}

	if needVia {
		progress(Tr("ViaVersion en güncel sürümü denetleniyor...", "Checking latest ViaVersion release..."))
		upd, ver, err := syncModrinthPackage(ctx, "viaversion", "viaversion", "paper", "", destDir, []string{"viaversion-"}, &manifest, force)
		if err == nil && upd {
			updatedCount++
			progress(Tr(fmt.Sprintf("ViaVersion güncellendi (%s)", ver), fmt.Sprintf("ViaVersion updated (%s)", ver)))
		}
	}

	if needSkins {
		progress(Tr("SkinsRestorer en güncel sürümü denetleniyor...", "Checking latest SkinsRestorer release..."))
		srLoader := "paper"
		srMCVer := ""
		if inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
			srLoader = platform
			srMCVer = mcVer
		}
		upd, ver, err := syncModrinthPackage(ctx, "skinsrestorer", "skinsrestorer", srLoader, srMCVer, destDir, []string{"skinsrestorer"}, &manifest, force)
		if err != nil {
			progress(Tr(fmt.Sprintf("Uyarı: SkinsRestorer denetlenemedi (%v).", err), fmt.Sprintf("Warning: SkinsRestorer check failed (%v).", err)))
		} else if upd {
			updatedCount++
			progress(Tr(fmt.Sprintf("SkinsRestorer güncellendi (%s)", ver), fmt.Sprintf("SkinsRestorer updated (%s)", ver)))
		}
	}

	manifest.LastCheckedAt = time.Now().UTC()
	saveManagedManifest(inst.Path, manifest)
	return updatedCount, criticalErr
}

// InstallSkinsRestorerForInstance installs or updates SkinsRestorer for Paper, Purpur, Fabric, or NeoForge servers.
func InstallSkinsRestorerForInstance(ctx context.Context, inst models.ServerInstance, progress func(string)) (string, error) {
	if progress == nil {
		progress = func(string) {}
	}
	var platform, destDir string
	switch inst.Engine {
	case models.EnginePaper, models.EnginePurpur:
		platform = "paper"
		destDir = filepath.Join(inst.Path, "plugins")
	case models.EngineFabric:
		platform = "fabric"
		destDir = filepath.Join(inst.Path, "mods")
	case models.EngineNeoForge:
		platform = "neoforge"
		destDir = filepath.Join(inst.Path, "mods")
	default:
		return "", fmt.Errorf("SkinsRestorer yalnizca Paper, Purpur, Fabric ve NeoForge motorlarinda desteklenir")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	manifest := loadManagedManifest(inst.Path)
	mcVer := ""
	if inst.Engine == models.EngineFabric || inst.Engine == models.EngineNeoForge {
		mcVer = effectiveCrossPlayMCVersion(inst.Engine, inst.MCVersion)
		if inst.Engine == models.EngineFabric && !hasFabricAPIDependencyJar(destDir) {
			progress(Tr("Fabric API bağımlılığı kuruluyor...", "Installing Fabric API dependency..."))
			_, _, _ = syncModrinthPackage(ctx, "fabric-api", "fabric-api", "fabric", mcVer, destDir, []string{"fabric-api-", "fabric_api-"}, &manifest, true)
		}
	}
	progress(Tr("SkinsRestorer en güncel sürümü kuruluyor...", "Installing latest SkinsRestorer..."))
	_, verLabel, err := syncModrinthPackage(ctx, "skinsrestorer", "skinsrestorer", platform, mcVer, destDir, []string{"skinsrestorer"}, &manifest, true)
	if err != nil {
		return "", err
	}
	saveManagedManifest(inst.Path, manifest)
	_ = SyncCustomSkins(inst)
	return verLabel, nil
}

func installCrossPlayPlugins(ctx context.Context, inst models.ServerInstance, progress func(string)) error {
	var configSubDir string
	switch inst.Engine {
	case models.EnginePaper, models.EnginePurpur:
		configSubDir = filepath.Join(inst.Path, "plugins", "Geyser-Spigot")
	case models.EngineFabric:
		configSubDir = filepath.Join(inst.Path, "config", "Geyser-Fabric")
	case models.EngineNeoForge:
		configSubDir = filepath.Join(inst.Path, "config", "Geyser-NeoForge")
	default:
		return nil
	}

	if _, err := RefreshManagedPackages(ctx, inst, true, progress); err != nil {
		return err
	}

	// Pre-configure Geyser port, Floodgate auth, and custom skin/cosmetic support
	if err := os.MkdirAll(configSubDir, 0o755); err == nil {
		cfgPath := filepath.Join(configSubDir, "config.yml")
		if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
			bedrockPort := inst.CrossPlay.BedrockPort
			if bedrockPort <= 0 {
				bedrockPort = inst.BedrockPort
			}
			if bedrockPort <= 0 {
				bedrockPort = 19132
			}
			webrtcPort := geyserWebrtcPort(inst)
			authType := "online"
			if inst.CrossPlay.Floodgate {
				authType = "floodgate"
			} else if inst.OfflineMode {
				authType = "offline"
			}
			yml := fmt.Sprintf(`bedrock:
  address: 0.0.0.0
  port: %d
  webrtc-port: %d
  transport: both
  clone-remote-port: false
  motd1: "%s"
  motd2: "SekaiLab MC Cross-Play"
remote:
  address: auto
  port: %d
  auth-type: %s
floodgate-key-file: key.pem
enable-custom-content: true
`, bedrockPort, webrtcPort, inst.Name, inst.JavaPort, authType)
			_ = os.WriteFile(cfgPath, []byte(yml), 0o644)
		}
	}
	return nil
}

func installModrinthLatest(ctx context.Context, slug, loader, mcVersion, destDir string) error {
	_, _, filename, dlURL, err := resolveModrinthLatestFile(ctx, slug, loader, mcVersion)
	if err != nil {
		return err
	}
	return downloadToFile(ctx, dlURL, filepath.Join(destDir, filename))
}

func getJSON(ctx context.Context, url string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0 (FutureGadgetLab)")
	resp, err := catalogClient.Do(req)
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

func downloadToFile(ctx context.Context, url, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0 (FutureGadgetLab)")
	resp, err := downloadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download HTTP %d for %s", resp.StatusCode, url)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	tmp := destPath + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(destPath)
		return os.Rename(tmp, destPath)
	}
	return nil
}

func reverseStrings(s []string) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func limitStrings(s []string, max int) []string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func extractSortedPaperVersions(groups map[string][]string) []string {
	seen := make(map[string]bool)
	var stable []string
	var all []string
	for _, list := range groups {
		for _, v := range list {
			v = strings.TrimSpace(v)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			all = append(all, v)
			lower := strings.ToLower(v)
			if !strings.Contains(lower, "-rc") &&
				!strings.Contains(lower, "-pre") &&
				!strings.Contains(lower, "-snapshot") &&
				!strings.Contains(lower, "-alpha") &&
				!strings.Contains(lower, "-beta") {
				stable = append(stable, v)
			}
		}
	}
	target := stable
	if len(target) == 0 {
		target = all
	}
	sort.Slice(target, func(i, j int) bool {
		return compareMCVersion(target[i], target[j]) > 0
	})
	return target
}

func compareMCVersion(a, b string) int {
	aBase, aSuffix, aHasSuffix := strings.Cut(a, "-")
	bBase, bSuffix, bHasSuffix := strings.Cut(b, "-")
	aParts := strings.Split(aBase, ".")
	bParts := strings.Split(bBase, ".")

	maxLen := len(aParts)
	if len(bParts) > maxLen {
		maxLen = len(bParts)
	}
	for i := 0; i < maxLen; i++ {
		var ai, bi int
		if i < len(aParts) {
			ai, _ = strconv.Atoi(aParts[i])
		}
		if i < len(bParts) {
			bi, _ = strconv.Atoi(bParts[i])
		}
		if ai != bi {
			if ai > bi {
				return 1
			}
			return -1
		}
	}
	if aHasSuffix != bHasSuffix {
		if !aHasSuffix {
			return 1
		}
		return -1
	}
	return strings.Compare(aSuffix, bSuffix)
}
