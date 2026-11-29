package engine

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	adoptiumAPIBase = "https://api.adoptium.net"
	jreMetaClient   = &http.Client{Timeout: 20 * time.Second}
	jreDLClient     = &http.Client{Timeout: 10 * time.Minute}
)

type managedJREMeta struct {
	Major       int       `json:"major"`
	ReleaseName string    `json:"releaseName"`
	Version     string    `json:"version"`
	InstalledAt time.Time `json:"installedAt"`
}

type JavaInfo struct {
	Detected bool   `json:"detected"`
	Path     string `json:"path"`
	Version  string `json:"version"`
	Major    int    `json:"major"`
}

var javaVersionRe = regexp.MustCompile(`version "([^"]+)"`)

// ParseJavaMajor extracts the major Java feature version (e.g. "25.0.1" -> 25, "1.8.0_402" -> 8).
func ParseJavaMajor(version string) int {
	v := strings.TrimSpace(version)
	if v == "" {
		return 0
	}
	v = strings.TrimLeft(v, "v")
	if idx := strings.IndexAny(v, "-_+"); idx > 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 {
		return 0
	}
	p0, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0
	}
	if p0 == 1 && len(parts) > 1 {
		if p1, err := strconv.Atoi(parts[1]); err == nil {
			return p1
		}
	}
	return p0
}

// RequiredJavaMajor returns the minimum Java major version required by a Minecraft release.
func RequiredJavaMajor(mcVersion string) int {
	base, _, _ := strings.Cut(strings.TrimSpace(mcVersion), "-")
	if base == "" || strings.EqualFold(base, "latest") {
		return 21
	}
	parts := strings.Split(base, ".")
	p0, _ := strconv.Atoi(parts[0])
	var p1, p2 int
	if len(parts) > 1 {
		p1, _ = strconv.Atoi(parts[1])
	}
	if len(parts) > 2 {
		p2, _ = strconv.Atoi(parts[2])
	}
	if p0 >= 26 {
		return 25
	}
	if p0 == 20 && p1 <= 4 {
		return 17
	}
	if p0 >= 20 {
		return 21
	}
	if p0 == 1 {
		if p1 >= 21 || (p1 == 20 && p2 >= 5) {
			return 21
		}
		if p1 >= 18 {
			return 17
		}
		if p1 == 17 {
			return 16
		}
	}
	return 21
}

// DetectJava returns the highest-version Java runtime available on this machine.
func DetectJava(preferredPath, dataDir string) JavaInfo {
	all := DetectAllJavas(preferredPath, dataDir)
	if len(all) == 0 {
		return JavaInfo{}
	}
	return all[0]
}

// DetectJavaForMCVersion selects the lowest-major installed Java runtime that meets
// the minimum version required by mcVersion (preferring preferredPath on equal major ties).
func DetectJavaForMCVersion(mcVersion, preferredPath, dataDir string) (JavaInfo, int, bool) {
	req := RequiredJavaMajor(mcVersion)
	all := DetectAllJavas(preferredPath, dataDir)
	selected, ok := selectJavaForMCVersion(all, req, preferredPath)
	return selected, req, ok
}

func selectJavaForMCVersion(all []JavaInfo, req int, preferredPath string) (JavaInfo, bool) {
	if len(all) == 0 {
		return JavaInfo{}, false
	}
	cleanPref := ""
	if preferredPath != "" {
		cleanPref = filepath.Clean(preferredPath)
	}
	bestMajor := 0
	for _, j := range all {
		if j.Major >= req && (bestMajor == 0 || j.Major < bestMajor) {
			bestMajor = j.Major
		}
	}
	if bestMajor == 0 {
		return all[0], false
	}
	if cleanPref != "" {
		for _, j := range all {
			if j.Major == bestMajor && strings.EqualFold(filepath.Clean(j.Path), cleanPref) {
				return j, true
			}
		}
	}
	for _, j := range all {
		if j.Major == bestMajor {
			return j, true
		}
	}
	return all[0], false
}

// DetectJavaForInstance selects the Java runtime for a server instance. If instanceJavaPath is explicitly
// configured and satisfies the Minecraft version requirement, it is honored before global/auto detection.
func DetectJavaForInstance(mcVersion, instanceJavaPath, globalJavaPath, dataDir string) (JavaInfo, int, bool) {
	req := RequiredJavaMajor(mcVersion)
	cleanInst := strings.TrimSpace(instanceJavaPath)
	if cleanInst != "" {
		cleanInst = filepath.Clean(cleanInst)
		all := DetectAllJavas(cleanInst, dataDir)
		for _, j := range all {
			if strings.EqualFold(j.Path, cleanInst) && j.Major >= req {
				return j, req, true
			}
		}
	}
	return DetectJavaForMCVersion(mcVersion, globalJavaPath, dataDir)
}

// DetectAllJavas discovers all installed Java runtimes sorted from highest major version to lowest.
func DetectAllJavas(preferredPath, dataDir string) []JavaInfo {
	candidates := []string{}
	if preferredPath != "" {
		candidates = append(candidates, preferredPath)
	}
	for _, envName := range []string{"SEKAILAB_JAVA_HOME", "SEKAILINK_JAVA_HOME"} {
		if env := strings.TrimSpace(os.Getenv(envName)); env != "" {
			candidates = append(candidates, javaBinaryInHome(env))
			break
		}
	}
	if dataDir != "" {
		candidates = appendManagedJRECandidates(candidates, dataDir)
		candidates = append(candidates, javaBinaryInHome(filepath.Join(dataDir, "runtime", "jre")))
		if parent := filepath.Dir(filepath.Clean(dataDir)); parent != "" && parent != dataDir {
			candidates = appendManagedJRECandidates(candidates, parent)
		}
	}
	if env := strings.TrimSpace(os.Getenv("JAVA_HOME")); env != "" {
		candidates = append(candidates, javaBinaryInHome(env))
	}
	if found, err := exec.LookPath(javaExeName()); err == nil {
		candidates = append(candidates, found)
	}
	if runtime.GOOS == "windows" {
		for _, root := range []string{
			`C:\Users\Kurisu\Tools\jre25`,
			`C:\Users\Kurisu\Tools\jdk25`,
			`C:\Users\Kurisu\Tools\jdk21`,
			filepath.Join(os.Getenv("USERPROFILE"), "Tools", "jre25"),
			filepath.Join(os.Getenv("USERPROFILE"), "Tools", "jdk25"),
			filepath.Join(os.Getenv("USERPROFILE"), "Tools", "jdk21"),
			`C:\Program Files\Eclipse Adoptium`,
			`C:\Program Files\Java`,
			`C:\Program Files\Microsoft`,
		} {
			if entries, err := os.ReadDir(root); err == nil {
				if hasJavaExe(root) {
					candidates = append(candidates, javaBinaryInHome(root))
				}
				for _, e := range entries {
					if e.IsDir() {
						candidates = append(candidates, javaBinaryInHome(filepath.Join(root, e.Name())))
					}
				}
			}
		}
	} else {
		roots := []string{"/usr/lib/jvm", "/opt/java", "/usr/local/java"}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			roots = append(roots,
				filepath.Join(home, ".jdks"),
				filepath.Join(home, ".sdkman", "candidates", "java"),
			)
		}
		for _, root := range roots {
			if entries, err := os.ReadDir(root); err == nil {
				if hasJavaExe(root) {
					candidates = append(candidates, javaBinaryInHome(root))
				}
				for _, e := range entries {
					if e.IsDir() {
						candidates = append(candidates, javaBinaryInHome(filepath.Join(root, e.Name())))
					}
				}
			}
		}
	}

	seen := make(map[string]bool)
	var foundList []JavaInfo
	for _, c := range candidates {
		c = filepath.Clean(c)
		if c == "" || c == "." || seen[c] {
			continue
		}
		seen[c] = true
		if info, err := os.Stat(c); err != nil || info.IsDir() {
			continue
		}
		ver := probeJavaVersion(c)
		if ver != "" {
			foundList = append(foundList, JavaInfo{
				Detected: true,
				Path:     c,
				Version:  ver,
				Major:    ParseJavaMajor(ver),
			})
		}
	}
	sort.SliceStable(foundList, func(i, j int) bool {
		return foundList[i].Major > foundList[j].Major
	})
	return foundList
}

func appendManagedJRECandidates(candidates []string, dir string) []string {
	candidates = append(candidates,
		javaBinaryInHome(filepath.Join(dir, "jre25")),
		javaBinaryInHome(filepath.Join(dir, "jre21")),
		javaBinaryInHome(filepath.Join(dir, "jre")),
	)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			lower := strings.ToLower(e.Name())
			if strings.Contains(lower, "tmp") || strings.Contains(lower, "staging") || strings.Contains(lower, "_old") {
				continue
			}
			if strings.HasPrefix(lower, "jre") || strings.HasPrefix(lower, "jdk") {
				candidates = append(candidates, javaBinaryInHome(filepath.Join(dir, e.Name())))
			}
		}
	}
	return candidates
}

func javaExeName() string {
	if runtime.GOOS == "windows" {
		return "java.exe"
	}
	return "java"
}

func javaBinaryInHome(home string) string {
	return filepath.Join(home, "bin", javaExeName())
}

func hasJavaExe(home string) bool {
	_, err := os.Stat(javaBinaryInHome(home))
	return err == nil
}

func javaEnvForBinary(javaPath string) []string {
	if javaPath == "" {
		return nil
	}
	jreRoot := filepath.Dir(filepath.Dir(filepath.Clean(javaPath)))
	_, hasJLIDir := os.Stat(filepath.Join(jreRoot, "lib", "jli"))
	_, hasJLIFile := os.Stat(filepath.Join(jreRoot, "lib", "libjli.so"))
	hasJLI := hasJLIDir == nil || hasJLIFile == nil
	if DetectPlatformMode() != "android" && (runtime.GOOS != "linux" || !hasJLI) {
		return nil
	}
	libPaths := []string{
		filepath.Join(jreRoot, "lib"),
		filepath.Join(jreRoot, "lib", "jli"),
		filepath.Join(jreRoot, "lib", "server"),
	}
	if existing := strings.TrimSpace(os.Getenv("LD_LIBRARY_PATH")); existing != "" {
		libPaths = append(libPaths, existing)
	}
	ldPath := strings.Join(libPaths, ":")

	baseEnv := os.Environ()
	out := make([]string, 0, len(baseEnv)+2)
	for _, entry := range baseEnv {
		if strings.HasPrefix(entry, "LD_LIBRARY_PATH=") || strings.HasPrefix(entry, "JAVA_HOME=") {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, "JAVA_HOME="+jreRoot, "LD_LIBRARY_PATH="+ldPath)
	return out
}

func probeJavaVersion(javaPath string) string {
	cmd := exec.Command(javaPath, "-version")
	configureCmdWindow(cmd)
	if env := javaEnvForBinary(javaPath); len(env) > 0 {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if DetectPlatformMode() == "android" {
			fmt.Fprintf(os.Stderr, "[SekaiLab MC] probeJavaVersion failed (%s): %v | output=%s\n", javaPath, err, strings.TrimSpace(string(out)))
		}
		return ""
	}
	text := string(out)
	if m := javaVersionRe.FindStringSubmatch(text); len(m) == 2 {
		return m[1]
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > 0 {
		return strings.TrimSpace(lines[0])
	}
	return "unknown"
}

func adoptiumOSArch() (osPart, archPart string, err error) {
	switch runtime.GOOS {
	case "windows":
		osPart = "windows"
	case "linux":
		osPart = "linux"
	default:
		return "", "", fmt.Errorf("automatic JRE download not supported on %s", runtime.GOOS)
	}
	switch runtime.GOARCH {
	case "amd64":
		archPart = "x64"
	case "arm64":
		archPart = "aarch64"
	default:
		return "", "", fmt.Errorf("unsupported CPU architecture for JRE: %s", runtime.GOARCH)
	}
	return osPart, archPart, nil
}

// ResolveLatestAdoptiumMajor queries Eclipse Adoptium for the latest compatible Java LTS release
// (or newer feature release when minMajor exceeds the latest LTS), falling back to max(25, minMajor) offline.
func ResolveLatestAdoptiumMajor(ctx context.Context, minMajor int) int {
	if minMajor <= 0 {
		minMajor = 21
	}
	fallback := 25
	if minMajor > fallback {
		fallback = minMajor
	}

	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	endpoint := strings.TrimRight(adoptiumAPIBase, "/") + "/v3/info/available_releases"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fallback
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	resp, err := jreMetaClient.Do(req)
	if err != nil {
		return fallback
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fallback
	}

	var info struct {
		AvailableReleases        []int `json:"available_releases"`
		AvailableLTSReleases     []int `json:"available_lts_releases"`
		MostRecentLTS            int   `json:"most_recent_lts"`
		MostRecentFeatureRelease int   `json:"most_recent_feature_release"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return fallback
	}

	bestLTS := info.MostRecentLTS
	for _, r := range info.AvailableLTSReleases {
		if r > bestLTS {
			bestLTS = r
		}
	}
	if bestLTS >= minMajor {
		return bestLTS
	}

	bestFeature := info.MostRecentFeatureRelease
	for _, r := range info.AvailableReleases {
		if r >= minMajor && r > bestFeature {
			bestFeature = r
		}
	}
	if bestFeature >= minMajor {
		return bestFeature
	}
	return fallback
}

func resolveAdoptiumLatestAsset(ctx context.Context, major int, osPart, archPart string) (downloadURL, releaseName string, size int64) {
	base := strings.TrimRight(adoptiumAPIBase, "/")
	fallbackURL := fmt.Sprintf("%s/v3/binary/latest/%d/ga/%s/%s/jre/hotspot/normal/eclipse?project=jdk", base, major, osPart, archPart)

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	endpoint := fmt.Sprintf("%s/v3/assets/latest/%d/hotspot?architecture=%s&image_type=jre&os=%s&vendor=eclipse", base, major, archPart, osPart)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fallbackURL, "", 0
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	resp, err := jreMetaClient.Do(req)
	if err != nil {
		return fallbackURL, "", 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fallbackURL, "", 0
	}

	var assets []struct {
		ReleaseName string `json:"release_name"`
		Binary      struct {
			Package struct {
				Link string `json:"link"`
				Size int64  `json:"size"`
			} `json:"package"`
		} `json:"binary"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&assets); err != nil {
		return fallbackURL, "", 0
	}
	for _, item := range assets {
		if item.Binary.Package.Link != "" {
			return item.Binary.Package.Link, strings.TrimSpace(item.ReleaseName), item.Binary.Package.Size
		}
	}
	return fallbackURL, "", 0
}

func readManagedJREMeta(javaBinPath string) (managedJREMeta, bool) {
	jreRoot := filepath.Dir(filepath.Dir(filepath.Clean(javaBinPath)))
	raw, err := os.ReadFile(filepath.Join(jreRoot, ".sekailab-jre-meta.json"))
	if err != nil {
		raw, err = os.ReadFile(filepath.Join(jreRoot, ".sekailink-jre-meta.json"))
	}
	if err != nil {
		return managedJREMeta{}, false
	}
	var meta managedJREMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return managedJREMeta{}, false
	}
	return meta, true
}

func isPathUnderDir(parent, target string) bool {
	if parent == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// CheckManagedJREUpdate checks if Java is missing, below minMajor, or behind the latest Adoptium build.
func CheckManagedJREUpdate(ctx context.Context, dataDir string, current JavaInfo, minMajor int) (needsInstall bool, targetMajor int, releaseName string) {
	targetMajor = ResolveLatestAdoptiumMajor(ctx, minMajor)
	osPart, archPart, err := adoptiumOSArch()
	if err == nil {
		_, releaseName, _ = resolveAdoptiumLatestAsset(ctx, targetMajor, osPart, archPart)
	}
	if !current.Detected || current.Major < minMajor {
		return true, targetMajor, releaseName
	}
	if targetMajor > current.Major {
		return true, targetMajor, releaseName
	}
	if isPathUnderDir(dataDir, current.Path) {
		if meta, ok := readManagedJREMeta(current.Path); ok {
			if releaseName != "" && meta.ReleaseName != "" && meta.ReleaseName != releaseName {
				return true, targetMajor, releaseName
			}
		}
	}
	return false, targetMajor, releaseName
}

// InstallManagedJRE downloads the latest compatible Eclipse Temurin JRE into dataDir/jre<major> for Desktop/Linux hosts.
func InstallManagedJRE(ctx context.Context, dataDir string, majorVersion int, progress func(string)) (JavaInfo, error) {
	var wrapped func(string, int)
	if progress != nil {
		wrapped = func(msg string, _ int) {
			progress(msg)
		}
	}
	return InstallManagedJREWithProgress(ctx, dataDir, majorVersion, wrapped)
}

// InstallManagedJREWithProgress downloads and installs the latest compatible Eclipse Temurin JRE with percentage updates.
func InstallManagedJREWithProgress(ctx context.Context, dataDir string, minMajor int, onProgress func(msg string, pct int)) (JavaInfo, error) {
	emit := func(msg string, pct int) {
		if onProgress != nil {
			onProgress(msg, pct)
		}
	}
	osPart, archPart, err := adoptiumOSArch()
	if err != nil {
		return JavaInfo{}, err
	}

	emit(Tr("En güncel Java sürümü denetleniyor...", "Checking latest Java release..."), 5)
	targetMajor := ResolveLatestAdoptiumMajor(ctx, minMajor)
	dlURL, releaseName, assetSize := resolveAdoptiumLatestAsset(ctx, targetMajor, osPart, archPart)

	emit(Tr(fmt.Sprintf("Java %d JRE indiriliyor...", targetMajor), fmt.Sprintf("Downloading Java %d JRE...", targetMajor)), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return JavaInfo{}, err
	}
	req.Header.Set("User-Agent", "SekaiLab-MC/0.1.0")
	resp, err := jreDLClient.Do(req)
	if err != nil {
		return JavaInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return JavaInfo{}, fmt.Errorf("adoptium download status %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "sekailab-jre-*")
	if err != nil {
		return JavaInfo{}, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	totalBytes := resp.ContentLength
	if totalBytes <= 0 && assetSize > 0 {
		totalBytes = assetSize
	}
	buf := make([]byte, 32*1024)
	var downloaded int64
	lastPct := 10
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := tmpFile.Write(buf[:n]); wErr != nil {
				tmpFile.Close()
				return JavaInfo{}, wErr
			}
			downloaded += int64(n)
			if totalBytes > 0 {
				rawPct := int((downloaded * 65) / totalBytes)
				pct := 10 + rawPct
				if pct > 75 {
					pct = 75
				}
				if pct >= lastPct+3 {
					lastPct = pct
					emit(Tr(fmt.Sprintf("Java %d JRE indiriliyor (%d%%)...", targetMajor, pct), fmt.Sprintf("Downloading Java %d JRE (%d%%)...", targetMajor, pct)), pct)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			tmpFile.Close()
			return JavaInfo{}, readErr
		}
	}
	if err := tmpFile.Close(); err != nil {
		return JavaInfo{}, err
	}

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return JavaInfo{}, err
	}
	extractTmp := filepath.Join(dataDir, fmt.Sprintf("jre_tmp_%d", time.Now().UnixNano()))
	if err := os.MkdirAll(extractTmp, 0o755); err != nil {
		return JavaInfo{}, err
	}
	defer os.RemoveAll(extractTmp)

	emit(Tr(fmt.Sprintf("Java %d JRE arşivden çıkarılıyor...", targetMajor), fmt.Sprintf("Extracting Java %d JRE archive...", targetMajor)), 80)
	if runtime.GOOS == "windows" {
		if err := extractZipSafe(tmpPath, extractTmp); err != nil {
			return JavaInfo{}, err
		}
	} else {
		if err := extractTarGzSafe(tmpPath, extractTmp); err != nil {
			return JavaInfo{}, err
		}
	}

	entries, err := os.ReadDir(extractTmp)
	if err != nil || len(entries) == 0 {
		return JavaInfo{}, fmt.Errorf("extracted JRE directory empty")
	}
	inner := extractTmp
	if len(entries) == 1 && entries[0].IsDir() && !hasJavaExe(extractTmp) {
		inner = filepath.Join(extractTmp, entries[0].Name())
	} else if !hasJavaExe(extractTmp) {
		for _, e := range entries {
			if e.IsDir() && hasJavaExe(filepath.Join(extractTmp, e.Name())) {
				inner = filepath.Join(extractTmp, e.Name())
				break
			}
		}
	}

	if runtime.GOOS != "windows" {
		binDir := filepath.Join(inner, "bin")
		if binEntries, err := os.ReadDir(binDir); err == nil {
			for _, be := range binEntries {
				if !be.IsDir() {
					_ = os.Chmod(filepath.Join(binDir, be.Name()), 0o755)
				}
			}
		}
	}

	emit(Tr(fmt.Sprintf("Java %d çalışma testi yapılıyor...", targetMajor), fmt.Sprintf("Testing Java %d runtime...", targetMajor)), 90)
	tmpBin := javaBinaryInHome(inner)
	ver := probeJavaVersion(tmpBin)
	if ver == "" {
		return JavaInfo{}, fmt.Errorf("JRE extracted but java binary failed to run")
	}

	jreRoot := filepath.Join(dataDir, fmt.Sprintf("jre%d", targetMajor))
	backupRoot := jreRoot + "_old"
	_ = os.RemoveAll(backupRoot)
	hadOld := false
	if _, statErr := os.Stat(jreRoot); statErr == nil {
		if err := os.Rename(jreRoot, backupRoot); err != nil {
			_ = os.RemoveAll(jreRoot)
		} else {
			hadOld = true
		}
	}
	if err := os.Rename(inner, jreRoot); err != nil {
		if hadOld {
			_ = os.Rename(backupRoot, jreRoot)
		}
		return JavaInfo{}, err
	}
	if hadOld {
		_ = os.RemoveAll(backupRoot)
	}

	binPath := javaBinaryInHome(jreRoot)
	parsedMajor := ParseJavaMajor(ver)
	if parsedMajor <= 0 {
		parsedMajor = targetMajor
	}
	meta := managedJREMeta{
		Major:       parsedMajor,
		ReleaseName: releaseName,
		Version:     ver,
		InstalledAt: time.Now().UTC(),
	}
	if metaBytes, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(jreRoot, ".sekailab-jre-meta.json"), metaBytes, 0o644)
	}

	emit(Tr(fmt.Sprintf("Java %d hazır (%s)", parsedMajor, ver), fmt.Sprintf("Java %d ready (%s)", parsedMajor, ver)), 100)
	return JavaInfo{
		Detected: true,
		Path:     binPath,
		Version:  ver,
		Major:    parsedMajor,
	}, nil
}

func extractZipSafe(zipPath, targetDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	cleanBase := filepath.Clean(targetDir) + string(os.PathSeparator)

	for _, f := range r.File {
		dest := filepath.Join(targetDir, f.Name)
		cleanDest := filepath.Clean(dest)
		if !strings.HasPrefix(cleanDest, cleanBase) && cleanDest != filepath.Clean(targetDir) {
			return fmt.Errorf("zip-slip blocked: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(cleanDest, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(cleanDest), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(cleanDest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func extractTarGzSafe(tarGzPath, targetDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanBase := filepath.Clean(targetDir) + string(os.PathSeparator)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		dest := filepath.Join(targetDir, hdr.Name)
		cleanDest := filepath.Clean(dest)
		if !strings.HasPrefix(cleanDest, cleanBase) && cleanDest != filepath.Clean(targetDir) {
			return fmt.Errorf("tar-slip blocked: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(cleanDest, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(cleanDest), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(cleanDest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		case tar.TypeSymlink:
			_ = os.MkdirAll(filepath.Dir(cleanDest), 0o755)
			_ = os.Remove(cleanDest)
			_ = os.Symlink(hdr.Linkname, cleanDest)
		}
	}
	return nil
}
