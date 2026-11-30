package portable

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/mkkurisu/sekailab-mc/internal/config"
)

// SanitizeFilename strips directory separators and OS-forbidden filename characters.
func SanitizeFilename(name string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	base = strings.Trim(base, ". ")
	if base == "" || base == "." || base == ".." {
		return "file"
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r < 32:
			b.WriteByte('_')
		case strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "file"
	}
	return out
}

// SlugifyName builds a clean ASCII-friendly segment for exported package filenames.
func SlugifyName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	replacer := strings.NewReplacer(
		"ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u",
	)
	s = replacer.Replace(s)
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if unicode.IsSpace(r) || r == '-' || r == '_' || r == '.' {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "sekailab"
	}
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	return out
}

// BuildBranchFolderName derives a clean, unique, human-readable top-level folder name
// for a Worldline branch inside a .slwp archive (e.g. "Alpha — Prime" -> "Alpha-Prime").
func BuildBranchFolderName(nodeName, fallbackID string, used map[string]bool) string {
	replacer := strings.NewReplacer(
		"Ç", "C", "ç", "c",
		"Ğ", "G", "ğ", "g",
		"İ", "I", "ı", "i",
		"Ö", "O", "ö", "o",
		"Ş", "S", "ş", "s",
		"Ü", "U", "ü", "u",
	)
	s := replacer.Replace(strings.TrimSpace(nodeName))

	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}

	cand := strings.Trim(b.String(), "-_")
	if len(cand) > 48 {
		cand = strings.Trim(cand[:48], "-_")
	}
	if cand == "" {
		fb := SanitizeFilename(fallbackID)
		if fb == "" || fb == "file" {
			cand = "world"
		} else {
			cand = fb
		}
	}

	switch strings.ToLower(cand) {
	case "worldlines", "world_files", "server_files", "template_files", "__macosx":
		cand += "-branch"
	}

	base := cand
	if used != nil {
		for idx := 2; used[strings.ToLower(cand)]; idx++ {
			suffix := fmt.Sprintf("-%d", idx)
			prefix := base
			if len(prefix)+len(suffix) > 48 {
				prefix = strings.Trim(prefix[:48-len(suffix)], "-_")
				if prefix == "" {
					prefix = "world"
				}
			}
			cand = prefix + suffix
		}
		used[strings.ToLower(cand)] = true
	}
	return cand
}

// ResolveCategoryDir ensures the OS archive root and returns the category path
// using fixed system-language naming ("mods", "skins", "servers", "worlds", "templates").
func ResolveCategoryDir(archiveRoot, systemLang, category string) (string, error) {
	dirs, err := config.EnsureArchiveSubdirs(archiveRoot, systemLang)
	if err != nil {
		return "", err
	}
	switch category {
	case "mods":
		return dirs.Mods, nil
	case "skins":
		return dirs.Skins, nil
	case "servers":
		return dirs.Servers, nil
	case "worlds":
		return dirs.Worlds, nil
	case "templates":
		return dirs.Templates, nil
	default:
		return dirs.Root, nil
	}
}

// BuildPackageFilename formats exported filenames permanently in systemLang regardless of active UI language.
func BuildPackageFilename(systemLang string, pkgType PackageType, baseName string, now time.Time) string {
	isTR := strings.HasPrefix(strings.ToLower(strings.TrimSpace(systemLang)), "tr")
	slug := SlugifyName(baseName)
	ts := now.Format("20060102_150405")

	var prefix, ext string
	switch pkgType {
	case PackageSLWP:
		ext = ".slwp"
		if isTR {
			prefix = "dunya"
		} else {
			prefix = "world"
		}
	case PackageSLTP:
		ext = ".sltp"
		if isTR {
			prefix = "sablon"
		} else {
			prefix = "template"
		}
	default:
		ext = ".slsf"
		if isTR {
			prefix = "sunucu"
		} else {
			prefix = "server"
		}
	}
	return fmt.Sprintf("%s_%s_%s%s", prefix, slug, ts, ext)
}

// MirrorFileToArchive copies an existing file atomically into the OS archive category folder.
func MirrorFileToArchive(archiveRoot, systemLang, category, filename, srcPath string) (string, error) {
	dir, err := ResolveCategoryDir(archiveRoot, systemLang, category)
	if err != nil {
		return "", err
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer in.Close()

	destName := SanitizeFilename(filename)
	destPath := filepath.Join(dir, destName)
	tmpPath := destPath + ".tmp"
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 64*1024)
	_, copyErr := io.CopyBuffer(out, in, buf)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", closeErr
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(destPath)
		if rErr := os.Rename(tmpPath, destPath); rErr != nil {
			_ = os.Remove(tmpPath)
			return "", rErr
		}
	}
	return destPath, nil
}

// MirrorBytesToArchive saves raw bytes atomically into the OS archive category folder.
func MirrorBytesToArchive(archiveRoot, systemLang, category, filename string, data []byte) (string, error) {
	dir, err := ResolveCategoryDir(archiveRoot, systemLang, category)
	if err != nil {
		return "", err
	}
	destName := SanitizeFilename(filename)
	destPath := filepath.Join(dir, destName)
	tmpPath := destPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(destPath)
		if rErr := os.Rename(tmpPath, destPath); rErr != nil {
			_ = os.Remove(tmpPath)
			return "", rErr
		}
	}
	return destPath, nil
}

// OpenFolderInOS launches the native desktop file manager on dir without blocking.
func OpenFolderInOS(dir string) error {
	if runtime.GOOS == "android" || strings.EqualFold(os.Getenv("SEKAILAB_PLATFORM"), "android") {
		return fmt.Errorf("Android uzerinde dosya yoneticisi bu uc noktadan acilamaz")
	}
	clean := filepath.Clean(dir)
	if clean == "" {
		return fmt.Errorf("gecersiz dizin")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", clean)
	case "darwin":
		cmd = exec.Command("open", clean)
	default:
		cmd = exec.Command("xdg-open", clean)
	}
	return cmd.Start()
}
