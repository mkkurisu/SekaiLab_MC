package portable

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

const (
	streamBufSize       = 64 * 1024
	maxManifestSizeByte = 8 * 1024 * 1024
)

// Manager handles streaming export/import of .slsf, .slwp, and .sltp portable containers.
type Manager struct {
	store *storage.Store
	mu    sync.Mutex
	jobs  map[string]*JobStatus
}

func NewManager(store *storage.Store) *Manager {
	return &Manager{
		store: store,
		jobs:  make(map[string]*JobStatus),
	}
}

func randomJobID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("job-%d", time.Now().UnixNano())
	}
	return "job-" + hex.EncodeToString(b[:])
}

func randomServerID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("srv-%d", time.Now().UnixNano())
	}
	return "srv-" + hex.EncodeToString(b[:])
}

func cloneJobStatus(j *JobStatus) JobStatus {
	cp := *j
	if len(j.Warnings) > 0 {
		cp.Warnings = append([]string(nil), j.Warnings...)
	}
	return cp
}

func (m *Manager) GetJob(id string) (JobStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return JobStatus{}, false
	}
	return cloneJobStatus(j), true
}

func (m *Manager) putJob(j *JobStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.jobs) > 64 {
		// Evict oldest finished jobs so long sessions remain bounded.
		var oldestID string
		var oldestAt time.Time
		for k, existing := range m.jobs {
			if existing.Done && (oldestID == "" || existing.UpdatedAt.Before(oldestAt)) {
				oldestID = k
				oldestAt = existing.UpdatedAt
			}
		}
		if oldestID != "" {
			delete(m.jobs, oldestID)
		}
	}
	m.jobs[j.ID] = j
}

func (m *Manager) updateJob(id string, fn func(*JobStatus)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[id]; ok {
		fn(j)
		j.UpdatedAt = time.Now().UTC()
	}
}

func (m *Manager) failJob(id string, err error) {
	m.updateJob(id, func(j *JobStatus) {
		j.Phase = "error"
		j.Error = err.Error()
		j.Done = true
	})
}

type exportEntry struct {
	srcPath string
	zipPath string
	size    int64
	mode    fs.FileMode
}

func isSecretOrCacheRel(relSlash string, baseLower string, isDir bool) bool {
	lowRel := strings.ToLower(strings.TrimPrefix(relSlash, "./"))
	topSeg := lowRel
	if idx := strings.IndexByte(topSeg, '/'); idx >= 0 {
		topSeg = topSeg[:idx]
	}
	if isDir {
		switch topSeg {
		case "cache", "versions", "libraries", "bundler", "logs", "crash-reports", "backups":
			return true
		}
		if strings.HasPrefix(lowRel, "plugins/playit") || strings.HasPrefix(lowRel, "plugins/portwarp") {
			return true
		}
		if baseLower == ".mixin.out" || baseLower == ".cache" || baseLower == "__macosx" {
			return true
		}
		return false
	}

	if strings.HasPrefix(baseLower, "playit") ||
		strings.HasPrefix(baseLower, "portwarp") ||
		strings.HasSuffix(baseLower, ".secret") ||
		strings.HasSuffix(baseLower, ".key") ||
		strings.HasSuffix(baseLower, ".pem") ||
		strings.HasSuffix(baseLower, ".jks") ||
		strings.HasSuffix(baseLower, ".p12") ||
		baseLower == ".env" ||
		strings.HasPrefix(baseLower, ".env.") ||
		baseLower == "sekailab-config.json" ||
		baseLower == "secret.txt" ||
		strings.Contains(lowRel, "/playit/") ||
		strings.Contains(lowRel, "/portwarp/") {
		return true
	}
	return false
}

func isCoreEngineBinaryRel(lowRel, baseLower string) bool {
	if strings.Contains(lowRel, "/") {
		return lowRel == "plugins/sekailabchathints.jar"
	}
	switch baseLower {
	case "server.jar", "bedrock_server", "bedrock_server.exe", "bedrock_server_symbols.debug", "start.bat", "start.sh":
		return true
	}
	if strings.HasSuffix(baseLower, ".jar") &&
		(strings.HasPrefix(baseLower, "paper") ||
			strings.HasPrefix(baseLower, "purpur") ||
			strings.HasPrefix(baseLower, "fabric-server") ||
			strings.HasPrefix(baseLower, "neoforge") ||
			strings.HasPrefix(baseLower, "powernukkitx")) {
		return true
	}
	return false
}

func usesBedrockWorldsDir(eng models.EngineType) bool {
	return eng == models.EngineBDS || eng == models.EnginePowerNukkitX
}

// StartExport spawns an asynchronous streaming export job for .slsf, .slwp, or .sltp.
func (m *Manager) StartExport(inst models.ServerInstance, pkgType PackageType, worldName string) (JobStatus, error) {
	if pkgType != PackageSLSF && pkgType != PackageSLWP && pkgType != PackageSLTP {
		return JobStatus{}, fmt.Errorf("gecersiz paket turu: %s", pkgType)
	}
	if strings.TrimSpace(inst.Path) == "" {
		return JobStatus{}, errors.New("sunucu dizini bulunamadi")
	}

	cfg := m.store.GetConfig()
	sysLang := cfg.SystemLanguage
	if sysLang == "" {
		sysLang = cfg.Language
	}
	category := "servers"
	baseName := inst.Name
	switch pkgType {
	case PackageSLWP:
		category = "worlds"
		if strings.TrimSpace(worldName) != "" {
			baseName = worldName
		} else if strings.TrimSpace(inst.ActiveWorld) != "" {
			baseName = inst.ActiveWorld
		}
	case PackageSLTP:
		category = "templates"
	}

	destDir, err := ResolveCategoryDir(cfg.ArchiveDir, sysLang, category)
	if err != nil {
		return JobStatus{}, fmt.Errorf("arsiv klasoru olusturulamadi: %w", err)
	}
	filename := BuildPackageFilename(sysLang, pkgType, baseName, time.Now())
	destPath := filepath.Join(destDir, filename)

	job := &JobStatus{
		ID:          randomJobID(),
		Kind:        "export",
		PackageType: pkgType,
		Phase:       "scanning",
		Percent:     2,
		Filename:    filename,
		OutputPath:  destPath,
		ServerID:    inst.ID,
		ServerName:  inst.Name,
		UpdatedAt:   time.Now().UTC(),
	}
	m.putJob(job)

	go m.runExportJob(job.ID, inst, pkgType, strings.TrimSpace(worldName), destPath)
	return cloneJobStatus(job), nil
}

func collectSLSFEntries(root string) ([]exportEntry, int64, error) {
	var out []exportEntry
	var total int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		baseLower := strings.ToLower(d.Name())
		lowRel := strings.ToLower(relSlash)

		if isSecretOrCacheRel(relSlash, baseLower, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if isCoreEngineBinaryRel(lowRel, baseLower) {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		out = append(out, exportEntry{
			srcPath: path,
			zipPath: "server_files/" + relSlash,
			size:    info.Size(),
			mode:    info.Mode(),
		})
		total += info.Size()
		return nil
	})
	return out, total, err
}

func collectWorldSubtree(srcDir, zipPrefix string) ([]exportEntry, int64, error) {
	info, err := os.Stat(srcDir)
	if err != nil || !info.IsDir() {
		return nil, 0, nil
	}
	var out []exportEntry
	var total int64
	err = filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == srcDir || d.IsDir() {
			return nil
		}
		if strings.EqualFold(d.Name(), "session.lock") {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		out = append(out, exportEntry{
			srcPath: path,
			zipPath: zipPrefix + "/" + filepath.ToSlash(rel),
			size:    fi.Size(),
			mode:    fi.Mode(),
		})
		total += fi.Size()
		return nil
	})
	return out, total, err
}

func collectSLWPEntries(inst models.ServerInstance, worldName string) ([]exportEntry, int64, string, string, error) {
	wName := strings.TrimSpace(worldName)
	if wName == "" {
		wName = strings.TrimSpace(inst.ActiveWorld)
	}
	isBedrock := usesBedrockWorldsDir(inst.Engine)
	if wName == "" {
		if isBedrock {
			wName = "Bedrock level"
		} else {
			wName = "world"
		}
	}

	var entries []exportEntry
	var total int64
	edition := "java"
	if isBedrock {
		edition = "bedrock"
		srcDir := filepath.Join(inst.Path, "worlds", wName)
		if _, err := os.Stat(srcDir); err != nil {
			srcDir = filepath.Join(inst.Path, wName)
		}
		e, s, err := collectWorldSubtree(srcDir, "world_files/overworld")
		if err != nil {
			return nil, 0, wName, edition, err
		}
		entries = append(entries, e...)
		total += s
	} else {
		roots := []struct {
			dir    string
			prefix string
		}{
			{filepath.Join(inst.Path, wName), "world_files/overworld"},
			{filepath.Join(inst.Path, wName+"_nether"), "world_files/nether"},
			{filepath.Join(inst.Path, wName+"_the_end"), "world_files/the_end"},
		}
		for _, r := range roots {
			e, s, err := collectWorldSubtree(r.dir, r.prefix)
			if err != nil {
				return nil, 0, wName, edition, err
			}
			entries = append(entries, e...)
			total += s
		}
	}
	if len(entries) == 0 {
		return nil, 0, wName, edition, fmt.Errorf("disa aktarilacak dunya dosyasi bulunamadi (%s)", wName)
	}
	return entries, total, wName, edition, nil
}

func collectSLTPEntries(inst models.ServerInstance) ([]exportEntry, int64, error) {
	templateDirs := []string{
		"mods",
		"plugins",
		"config",
		"datapacks",
		"resourcepacks",
		"resource_packs",
		"behavior_packs",
		"sekailab_skins",
	}
	var out []exportEntry
	var total int64

	for _, relRoot := range templateDirs {
		absRoot := filepath.Join(inst.Path, relRoot)
		st, err := os.Stat(absRoot)
		if err != nil || !st.IsDir() {
			continue
		}
		walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			relFromInst, rErr := filepath.Rel(inst.Path, path)
			if rErr != nil {
				return rErr
			}
			relSlash := filepath.ToSlash(relFromInst)
			baseLower := strings.ToLower(d.Name())
			lowRel := strings.ToLower(relSlash)

			if isSecretOrCacheRel(relSlash, baseLower, d.IsDir()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if isCoreEngineBinaryRel(lowRel, baseLower) {
				return nil
			}
			fi, sErr := d.Info()
			if sErr != nil || !fi.Mode().IsRegular() {
				return nil
			}
			out = append(out, exportEntry{
				srcPath: path,
				zipPath: "template_files/" + relSlash,
				size:    fi.Size(),
				mode:    fi.Mode(),
			})
			total += fi.Size()
			return nil
		})
		if walkErr != nil {
			return nil, 0, walkErr
		}
	}

	// Include active world's datapacks folder if present
	activeWorld := strings.TrimSpace(inst.ActiveWorld)
	if activeWorld == "" {
		activeWorld = "world"
	}
	dpDir := filepath.Join(inst.Path, activeWorld, "datapacks")
	if st, err := os.Stat(dpDir); err == nil && st.IsDir() {
		if dpEntries, dpBytes, dpErr := collectWorldSubtree(dpDir, "template_files/datapacks"); dpErr == nil {
			out = append(out, dpEntries...)
			total += dpBytes
		}
	}

	// Include player skin assignment index file if present
	assignFile := filepath.Join(inst.Path, "sekailab_skin_assignments.json")
	if fi, err := os.Stat(assignFile); err == nil && fi.Mode().IsRegular() {
		out = append(out, exportEntry{
			srcPath: assignFile,
			zipPath: "template_files/sekailab_skin_assignments.json",
			size:    fi.Size(),
			mode:    fi.Mode(),
		})
		total += fi.Size()
	}

	if len(out) == 0 {
		return nil, 0, errors.New("sablon olarak disa aktarilacak mod, eklenti, ayar veya skin bulunamadi")
	}
	return out, total, nil
}

func (m *Manager) runExportJob(jobID string, inst models.ServerInstance, pkgType PackageType, worldName, destPath string) {
	var (
		entries  []exportEntry
		total    int64
		wName    string
		edition  string
		scanErr  error
	)

	switch pkgType {
	case PackageSLSF:
		entries, total, scanErr = collectSLSFEntries(inst.Path)
	case PackageSLWP:
		entries, total, wName, edition, scanErr = collectSLWPEntries(inst, worldName)
	case PackageSLTP:
		entries, total, scanErr = collectSLTPEntries(inst)
	}
	if scanErr != nil {
		m.failJob(jobID, scanErr)
		return
	}

	manifest := PackageManifest{
		FormatVersion:   FormatVersion,
		PackageType:     pkgType,
		CreatedAt:       time.Now().UTC(),
		AppVersion:      "0.1.0",
		SourceOS:        runtime.GOOS,
		SourceArch:      runtime.GOARCH,
		FileCount:       len(entries),
		TotalBytes:      total,
		ExcludedSecrets: true,
	}
	if pkgType == PackageSLSF {
		manifest.Server = snapshotFromInstance(inst)
	} else if pkgType == PackageSLWP {
		manifest.WorldName = wName
		manifest.Edition = edition
	} else {
		manifest.Server = snapshotFromInstance(inst)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		m.failJob(jobID, err)
		return
	}

	m.updateJob(jobID, func(j *JobStatus) {
		j.Phase = "packing"
		j.TotalFiles = len(entries)
		j.TotalBytes = total
		j.Percent = 5
	})

	tmpPath := destPath + ".tmp"
	outFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		m.failJob(jobID, err)
		return
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(outFile)
	_ = zw.SetComment(fmt.Sprintf("SekaiLab MC Package (%s formatVersion=%d)", pkgType, FormatVersion))

	// Write manifest at archive root first so importers inspect it fast.
	mw, err := zw.CreateHeader(&zip.FileHeader{
		Name:     ManifestFilename,
		Method:   zip.Deflate,
		Modified: time.Now(),
	})
	if err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		m.failJob(jobID, err)
		return
	}
	if _, err := mw.Write(manifestBytes); err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		m.failJob(jobID, err)
		return
	}

	buf := make([]byte, streamBufSize)
	var processedBytes int64
	lastTick := time.Now()

	for i, entry := range entries {
		hdr := &zip.FileHeader{
			Name:     entry.zipPath,
			Method:   zip.Deflate,
			Modified: time.Now(),
		}
		hdr.SetMode(entry.mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			m.failJob(jobID, err)
			return
		}
		in, err := os.Open(entry.srcPath)
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			m.failJob(jobID, err)
			return
		}

		for {
			nr, rErr := in.Read(buf)
			if nr > 0 {
				if _, wErr := w.Write(buf[:nr]); wErr != nil {
					_ = in.Close()
					_ = zw.Close()
					_ = outFile.Close()
					m.failJob(jobID, wErr)
					return
				}
				processedBytes += int64(nr)
				if time.Since(lastTick) >= 120*time.Millisecond {
					lastTick = time.Now()
					pct := 95
					if total > 0 {
						pct = 5 + int((processedBytes*90)/total)
					}
					if pct > 97 {
						pct = 97
					}
					m.updateJob(jobID, func(j *JobStatus) {
						j.ProcessedBytes = processedBytes
						j.ProcessedFiles = i
						j.CurrentFile = entry.zipPath
						j.Percent = pct
					})
				}
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				_ = in.Close()
				_ = zw.Close()
				_ = outFile.Close()
				m.failJob(jobID, rErr)
				return
			}
		}
		_ = in.Close()
	}

	m.updateJob(jobID, func(j *JobStatus) {
		j.Phase = "finalizing"
		j.ProcessedBytes = processedBytes
		j.ProcessedFiles = len(entries)
		j.Percent = 98
	})

	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		m.failJob(jobID, err)
		return
	}
	if err := outFile.Close(); err != nil {
		m.failJob(jobID, err)
		return
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(destPath)
		if rErr := os.Rename(tmpPath, destPath); rErr != nil {
			m.failJob(jobID, rErr)
			return
		}
	}
	cleanupTmp = false

	m.updateJob(jobID, func(j *JobStatus) {
		j.Phase = "done"
		j.Percent = 100
		j.CurrentFile = ""
		j.Done = true
	})
}

func validateZipEntryPath(name string) (string, error) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if cleaned == "" || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("guvenlik hatasi (gecersiz arsiv yolu): %s", name)
	}
	if len(cleaned) >= 2 && cleaned[1] == ':' {
		return "", fmt.Errorf("guvenlik hatasi (surucu yolu engellendi): %s", name)
	}
	parts := strings.Split(cleaned, "/")
	for _, seg := range parts {
		if seg == ".." {
			return "", fmt.Errorf("guvenlik hatasi (zip-slip engellendi): %s", name)
		}
	}
	return cleaned, nil
}

// StartImportFromTempFile validates and extracts a streamed .slsf, .slwp, or .sltp archive.
// It always removes tempArchivePath when finished.
func (m *Manager) StartImportFromTempFile(
	tempArchivePath string,
	origFilename string,
	targetServerID string,
	customName string,
	adaptEngine string,
	platformMode string,
) (JobStatus, error) {
	if strings.TrimSpace(tempArchivePath) == "" {
		return JobStatus{}, errors.New("arsiv dosyasi belirtilmedi")
	}

	pkgType := PackageSLSF
	lowName := strings.ToLower(strings.TrimSpace(origFilename))
	switch {
	case strings.HasSuffix(lowName, ".slwp"):
		pkgType = PackageSLWP
	case strings.HasSuffix(lowName, ".sltp"):
		pkgType = PackageSLTP
	}

	job := &JobStatus{
		ID:          randomJobID(),
		Kind:        "import",
		PackageType: pkgType,
		Phase:       "scanning",
		Percent:     2,
		Filename:    SanitizeFilename(origFilename),
		ServerID:    strings.TrimSpace(targetServerID),
		UpdatedAt:   time.Now().UTC(),
	}
	m.putJob(job)

	go m.runImportJob(
		job.ID,
		tempArchivePath,
		strings.TrimSpace(targetServerID),
		strings.TrimSpace(customName),
		strings.TrimSpace(adaptEngine),
		strings.TrimSpace(platformMode),
	)
	return cloneJobStatus(job), nil
}

func (m *Manager) pickNonCollidingPorts(wantJava, wantBedrock int) (int, int) {
	used := make(map[int]bool)
	for _, existing := range m.store.ListInstances() {
		if existing.JavaPort > 0 {
			used[existing.JavaPort] = true
		}
		if existing.BedrockPort > 0 {
			used[existing.BedrockPort] = true
		}
	}
	j := wantJava
	if j > 0 {
		for used[j] {
			j++
		}
		used[j] = true
	}
	b := wantBedrock
	if b > 0 {
		for used[b] {
			b++
		}
	}
	return j, b
}

func (m *Manager) uniqueWorldFolder(inst models.ServerInstance, desired string) string {
	base := SanitizeFilename(desired)
	if base == "" {
		base = "world"
	}
	exists := func(cand string) bool {
		if usesBedrockWorldsDir(inst.Engine) {
			_, err := os.Stat(filepath.Join(inst.Path, "worlds", cand))
			return err == nil
		}
		_, err := os.Stat(filepath.Join(inst.Path, cand))
		return err == nil
	}
	if !exists(base) {
		return base
	}
	for i := 1; i < 1000; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if !exists(cand) {
			return cand
		}
	}
	return fmt.Sprintf("%s_%d", base, time.Now().Unix())
}

func extractZipFileBuffered(zf *zip.File, destPath string, buf []byte, onChunk func(int)) error {
	if zf.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("sembolik baglanti arsivde engellendi: %s", zf.Name)
	}
	if zf.FileInfo().IsDir() {
		return os.MkdirAll(destPath, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	for {
		nr, rErr := rc.Read(buf)
		if nr > 0 {
			if _, wErr := out.Write(buf[:nr]); wErr != nil {
				_ = out.Close()
				return wErr
			}
			if onChunk != nil {
				onChunk(nr)
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			_ = out.Close()
			return rErr
		}
	}
	return out.Close()
}

func (m *Manager) runImportJob(
	jobID string,
	tempArchivePath string,
	targetServerID string,
	customName string,
	adaptEngine string,
	platformMode string,
) {
	defer os.Remove(tempArchivePath)

	zr, err := zip.OpenReader(tempArchivePath)
	if err != nil {
		m.failJob(jobID, fmt.Errorf("paket arsivi okunamadi: %w", err))
		return
	}
	defer zr.Close()

	var manifestFile *zip.File
	var totalBytes int64
	for _, f := range zr.File {
		normName, vErr := validateZipEntryPath(f.Name)
		if vErr != nil {
			m.failJob(jobID, vErr)
			return
		}
		if normName == ManifestFilename {
			manifestFile = f
		}
		if !f.FileInfo().IsDir() {
			totalBytes += int64(f.UncompressedSize64)
		}
	}

	if manifestFile == nil {
		m.failJob(jobID, errors.New("paket icinde sekailab.manifest.json bulunamadi"))
		return
	}
	mrc, err := manifestFile.Open()
	if err != nil {
		m.failJob(jobID, err)
		return
	}
	mRaw, err := io.ReadAll(io.LimitReader(mrc, maxManifestSizeByte))
	_ = mrc.Close()
	if err != nil {
		m.failJob(jobID, err)
		return
	}

	var manifest PackageManifest
	if err := json.Unmarshal(mRaw, &manifest); err != nil {
		m.failJob(jobID, fmt.Errorf("manifest JSON hatali: %w", err))
		return
	}
	if manifest.FormatVersion < 1 || manifest.FormatVersion > FormatVersion {
		m.failJob(jobID, fmt.Errorf("desteklenmeyen paket surumu (v%d)", manifest.FormatVersion))
		return
	}
	if manifest.PackageType != PackageSLSF && manifest.PackageType != PackageSLWP && manifest.PackageType != PackageSLTP {
		m.failJob(jobID, fmt.Errorf("gecersiz manifest paket turu: %s", manifest.PackageType))
		return
	}

	m.updateJob(jobID, func(j *JobStatus) {
		j.PackageType = manifest.PackageType
		j.Phase = "extracting"
		j.TotalFiles = len(zr.File)
		j.TotalBytes = totalBytes
		j.Percent = 5
	})

	buf := make([]byte, streamBufSize)
	var processedBytes int64
	lastTick := time.Now()
	reportProgress := func(idx int, curPath string) {
		if time.Since(lastTick) < 120*time.Millisecond {
			return
		}
		lastTick = time.Now()
		pct := 95
		if totalBytes > 0 {
			pct = 5 + int((processedBytes*90)/totalBytes)
		}
		if pct > 97 {
			pct = 97
		}
		m.updateJob(jobID, func(j *JobStatus) {
			j.ProcessedBytes = processedBytes
			j.ProcessedFiles = idx
			j.CurrentFile = curPath
			j.Percent = pct
		})
	}

	switch manifest.PackageType {
	case PackageSLSF:
		if manifest.Server == nil {
			m.failJob(jobID, errors.New("sunucu paketi icinde sunucu yapilandirmasi eksik"))
			return
		}
		snap := manifest.Server
		id := randomServerID()
		destDir := filepath.Join(m.store.ServersDir(), id)
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			m.failJob(jobID, err)
			return
		}
		cleanDestOnErr := true
		defer func() {
			if cleanDestOnErr {
				_ = os.RemoveAll(destDir)
			}
		}()

		eng := snap.Engine
		var warnings []string
		var adaptedFrom, adaptedTo string
		if eng == models.EngineBDS && strings.EqualFold(platformMode, "android") && strings.ToLower(adaptEngine) != "keep" {
			eng = models.EnginePowerNukkitX
			adaptedFrom = string(models.EngineBDS)
			adaptedTo = string(models.EnginePowerNukkitX)
			warnings = append(warnings,
				"Resmi BDS ikilisi Android üzerinde doğrudan çalışmadığı için motor otomatik olarak PowerNukkitX olarak uyarlandı (dünya ve skinler korundu).",
			)
		}

		jPort, bPort := m.pickNonCollidingPorts(snap.JavaPort, snap.BedrockPort)
		if (snap.JavaPort > 0 && jPort != snap.JavaPort) || (snap.BedrockPort > 0 && bPort != snap.BedrockPort) {
			warnings = append(warnings, fmt.Sprintf("Port çakışmasını önlemek için portlar güncellendi (Java:%d / Bedrock:%d).", jPort, bPort))
		}

		cleanRoot := filepath.Clean(destDir)
		cleanPrefix := cleanRoot + string(os.PathSeparator)

		for idx, f := range zr.File {
			normName, _ := validateZipEntryPath(f.Name)
			if normName == ManifestFilename || !strings.HasPrefix(normName, "server_files/") {
				continue
			}
			rel := strings.TrimPrefix(normName, "server_files/")
			if rel == "" {
				continue
			}
			destPath := filepath.Join(cleanRoot, filepath.FromSlash(rel))
			cleanDest := filepath.Clean(destPath)
			if !strings.HasPrefix(cleanDest, cleanPrefix) {
				m.failJob(jobID, fmt.Errorf("guvenlik hatasi (zip-slip engellendi): %s", f.Name))
				return
			}
			err := extractZipFileBuffered(f, cleanDest, buf, func(n int) {
				processedBytes += int64(n)
				reportProgress(idx, rel)
			})
			if err != nil {
				m.failJob(jobID, err)
				return
			}
		}

		srvName := strings.TrimSpace(customName)
		if srvName == "" {
			srvName = strings.TrimSpace(snap.Name)
		}
		if srvName == "" {
			srvName = "Imported Server"
		}
		if eng == models.EngineBDS || eng == models.EnginePowerNukkitX {
			snap.CrossPlay.Enabled = false
		}

		inst := models.ServerInstance{
			ID:               id,
			Name:             srvName,
			Engine:           eng,
			MCVersion:        snap.MCVersion,
			CrossPlay:        snap.CrossPlay,
			JavaPort:         jPort,
			BedrockPort:      bPort,
			MemoryMB:         snap.MemoryMB,
			JVMPreset:        snap.JVMPreset,
			AutoRestart:      snap.AutoRestart,
			AutoBackup:       snap.AutoBackup,
			ChatCommands:     snap.ChatCommands,
			Eco:              snap.Eco,
			OfflineMode:      snap.OfflineMode,
			AllowCustomSkins: snap.AllowCustomSkins,
			EULAAccepted:     snap.EULAAccepted,
			CreatedAt:        time.Now().UTC(),
			Path:             destDir,
			Status:           models.StatusOffline,
			ActiveWorld:      snap.ActiveWorld,
			WorldSeed:        snap.WorldSeed,
			SpawnCoords:      snap.SpawnCoords,
			SpawnBiome:       snap.SpawnBiome,
			SpawnPinned:      snap.SpawnPinned,
		}
		if err := m.store.SaveInstance(inst); err != nil {
			m.failJob(jobID, err)
			return
		}
		cleanDestOnErr = false

		m.updateJob(jobID, func(j *JobStatus) {
			j.Phase = "done"
			j.Percent = 100
			j.ProcessedBytes = processedBytes
			j.ProcessedFiles = len(zr.File)
			j.CurrentFile = ""
			j.ServerID = inst.ID
			j.ServerName = inst.Name
			j.EngineAdaptedFrom = adaptedFrom
			j.EngineAdaptedTo = adaptedTo
			j.Warnings = warnings
			j.Done = true
		})

	case PackageSLWP:
		targetInst, err := m.store.GetInstance(targetServerID)
		if err != nil {
			m.failJob(jobID, errors.New("dunya ice aktarmak icin gecerli bir hedef sunucu secin"))
			return
		}
		desired := strings.TrimSpace(customName)
		if desired == "" {
			desired = strings.TrimSpace(manifest.WorldName)
		}
		destWorldName := m.uniqueWorldFolder(targetInst, desired)
		targetIsBedrock := usesBedrockWorldsDir(targetInst.Engine)

		var warnings []string
		if manifest.Edition != "" && ((manifest.Edition == "bedrock" && !targetIsBedrock) || (manifest.Edition == "java" && targetIsBedrock)) {
			warnings = append(warnings, fmt.Sprintf("Paket surumu (%s) ile hedef motor (%s) farkli; dosya formati donusturulmeden kopyalandi.", manifest.Edition, targetInst.Engine))
		}

		cleanInstRoot := filepath.Clean(targetInst.Path)
		cleanInstPrefix := cleanInstRoot + string(os.PathSeparator)

		for idx, f := range zr.File {
			normName, _ := validateZipEntryPath(f.Name)
			if normName == ManifestFilename || !strings.HasPrefix(normName, "world_files/") {
				continue
			}
			relAfterWorld := strings.TrimPrefix(normName, "world_files/")
			if relAfterWorld == "" {
				continue
			}

			var subDir, innerRel string
			switch {
			case strings.HasPrefix(relAfterWorld, "overworld/"):
				innerRel = strings.TrimPrefix(relAfterWorld, "overworld/")
				if targetIsBedrock {
					subDir = filepath.Join("worlds", destWorldName)
				} else {
					subDir = destWorldName
				}
			case strings.HasPrefix(relAfterWorld, "nether/"):
				if targetIsBedrock {
					continue
				}
				innerRel = strings.TrimPrefix(relAfterWorld, "nether/")
				subDir = destWorldName + "_nether"
			case strings.HasPrefix(relAfterWorld, "the_end/"):
				if targetIsBedrock {
					continue
				}
				innerRel = strings.TrimPrefix(relAfterWorld, "the_end/")
				subDir = destWorldName + "_the_end"
			default:
				innerRel = relAfterWorld
				if targetIsBedrock {
					subDir = filepath.Join("worlds", destWorldName)
				} else {
					subDir = destWorldName
				}
			}
			if innerRel == "" {
				continue
			}
			destPath := filepath.Clean(filepath.Join(cleanInstRoot, subDir, filepath.FromSlash(innerRel)))
			if !strings.HasPrefix(destPath, cleanInstPrefix) {
				m.failJob(jobID, fmt.Errorf("guvenlik hatasi (zip-slip engellendi): %s", f.Name))
				return
			}
			if err := extractZipFileBuffered(f, destPath, buf, func(n int) {
				processedBytes += int64(n)
				reportProgress(idx, innerRel)
			}); err != nil {
				m.failJob(jobID, err)
				return
			}
		}

		m.updateJob(jobID, func(j *JobStatus) {
			j.Phase = "done"
			j.Percent = 100
			j.ProcessedBytes = processedBytes
			j.ProcessedFiles = len(zr.File)
			j.CurrentFile = ""
			j.ServerID = targetInst.ID
			j.ServerName = destWorldName
			j.Warnings = warnings
			j.Done = true
		})

	case PackageSLTP:
		targetInst, err := m.store.GetInstance(targetServerID)
		if err != nil {
			m.failJob(jobID, errors.New("sablon ice aktarmak icin gecerli bir hedef sunucu secin"))
			return
		}
		cleanInstRoot := filepath.Clean(targetInst.Path)
		cleanInstPrefix := cleanInstRoot + string(os.PathSeparator)

		for idx, f := range zr.File {
			normName, _ := validateZipEntryPath(f.Name)
			if normName == ManifestFilename || !strings.HasPrefix(normName, "template_files/") {
				continue
			}
			rel := strings.TrimPrefix(normName, "template_files/")
			if rel == "" {
				continue
			}
			lowRel := strings.ToLower(rel)
			if lowRel == "server.properties" || lowRel == "eula.txt" || lowRel == "ops.json" ||
				strings.HasPrefix(lowRel, "worlds/") || strings.HasPrefix(lowRel, "world/") {
				continue
			}
			destPath := filepath.Clean(filepath.Join(cleanInstRoot, filepath.FromSlash(rel)))
			if !strings.HasPrefix(destPath, cleanInstPrefix) {
				m.failJob(jobID, fmt.Errorf("guvenlik hatasi (zip-slip engellendi): %s", f.Name))
				return
			}
			if err := extractZipFileBuffered(f, destPath, buf, func(n int) {
				processedBytes += int64(n)
				reportProgress(idx, rel)
			}); err != nil {
				m.failJob(jobID, err)
				return
			}
		}

		m.updateJob(jobID, func(j *JobStatus) {
			j.Phase = "done"
			j.Percent = 100
			j.ProcessedBytes = processedBytes
			j.ProcessedFiles = len(zr.File)
			j.CurrentFile = ""
			j.ServerID = targetInst.ID
			j.ServerName = targetInst.Name
			j.Done = true
		})
	}
}
