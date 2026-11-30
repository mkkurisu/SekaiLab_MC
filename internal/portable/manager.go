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
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

const (
	streamBufSize           = 64 * 1024
	maxManifestSizeByte     = 8 * 1024 * 1024
	netherArchiveSubdirName = "__sekailab_nether"
	endArchiveSubdirName    = "__sekailab_the_end"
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
	srcPath      string
	srcZipPath   string
	srcZipMember string
	rawBytes     []byte
	zipPath      string
	size         int64
	mode         fs.FileMode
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

func usesSplitDimensionDirs(eng models.EngineType) bool {
	return eng == models.EnginePaper || eng == models.EnginePurpur
}

func writeWorldlineGraphAtomic(serverDir string, graph models.WorldlineGraph) error {
	wlDir := filepath.Join(serverDir, "worldlines")
	if err := os.MkdirAll(filepath.Join(wlDir, "snapshots"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(wlDir, "thumbs"), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(wlDir, "graph.json")
	tmp := fmt.Sprintf("%s.tmp.%d", target, time.Now().UnixNano())
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(target)
		if rErr := os.Rename(tmp, target); rErr != nil {
			_ = os.Remove(tmp)
			return rErr
		}
	}
	return nil
}

func rewriteWorldlineGraphServerID(serverDir, newServerID string) error {
	graphPath := filepath.Join(serverDir, "worldlines", "graph.json")
	raw, err := os.ReadFile(graphPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var graph models.WorldlineGraph
	if err := json.Unmarshal(raw, &graph); err != nil {
		return fmt.Errorf("worldlines/graph.json okunamadi: %w", err)
	}
	graph.ServerID = newServerID
	return writeWorldlineGraphAtomic(serverDir, graph)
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

func addUniqueExportEntry(entries *[]exportEntry, total *int64, seen map[string]bool, e exportEntry) bool {
	if e.zipPath == "" || seen[e.zipPath] {
		return false
	}
	seen[e.zipPath] = true
	*entries = append(*entries, e)
	*total += e.size
	return true
}

func walkBranchDirMapped(
	srcDir string,
	mapRel func(relSlash string) string,
	entries *[]exportEntry,
	total *int64,
	seen map[string]bool,
) (int, error) {
	info, err := os.Stat(srcDir)
	if err != nil || !info.IsDir() {
		return 0, nil
	}
	added := 0
	walkErr := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if p == srcDir || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.EqualFold(name, "session.lock") || name == "LOCK" {
			return nil
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		destZip := mapRel(filepath.ToSlash(rel))
		if destZip == "" {
			return nil
		}
		if addUniqueExportEntry(entries, total, seen, exportEntry{
			srcPath: p,
			zipPath: destZip,
			size:    fi.Size(),
			mode:    fi.Mode(),
		}) {
			added++
		}
		return nil
	})
	return added, walkErr
}

func collectLiveBranchEntries(
	inst models.ServerInstance,
	worldName string,
	nodeID string,
	folderName string,
	isBedrock bool,
	entries *[]exportEntry,
	total *int64,
	seen map[string]bool,
) (int, error) {
	if isBedrock {
		srcDir := filepath.Join(inst.Path, "worlds", worldName)
		if _, err := os.Stat(srcDir); err != nil {
			srcDir = filepath.Join(inst.Path, worldName)
		}
		return walkBranchDirMapped(srcDir, func(rel string) string {
			return folderName + "/" + rel
		}, entries, total, seen)
	}

	addedTotal := 0
	netherMapper := func(rel string) string {
		low := strings.ToLower(rel)
		if strings.HasPrefix(low, "dim-1/") {
			return folderName + "/DIM-1/" + rel[len("dim-1/"):]
		}
		return "worldlines/dim_meta/" + nodeID + "/nether/" + rel
	}
	endMapper := func(rel string) string {
		low := strings.ToLower(rel)
		if strings.HasPrefix(low, "dim1/") {
			return folderName + "/DIM1/" + rel[len("dim1/"):]
		}
		return "worldlines/dim_meta/" + nodeID + "/the_end/" + rel
	}
	overworldMapper := func(rel string) string {
		return folderName + "/" + rel
	}

	// Collect split Paper/Purpur dimensions first so their active DIM-1/DIM1 win over any stale folders.
	var steps []struct {
		dir    string
		mapper func(string) string
	}
	if usesSplitDimensionDirs(inst.Engine) {
		steps = []struct {
			dir    string
			mapper func(string) string
		}{
			{filepath.Join(inst.Path, worldName+"_nether"), netherMapper},
			{filepath.Join(inst.Path, worldName+"_the_end"), endMapper},
			{filepath.Join(inst.Path, worldName), overworldMapper},
		}
	} else {
		steps = []struct {
			dir    string
			mapper func(string) string
		}{
			{filepath.Join(inst.Path, worldName), overworldMapper},
			{filepath.Join(inst.Path, worldName+"_nether"), netherMapper},
			{filepath.Join(inst.Path, worldName+"_the_end"), endMapper},
		}
	}

	for _, st := range steps {
		cnt, err := walkBranchDirMapped(st.dir, st.mapper, entries, total, seen)
		if err != nil {
			return addedTotal, err
		}
		addedTotal += cnt
	}
	return addedTotal, nil
}

func collectSnapshotZipBranchEntries(
	snapPath string,
	nodeID string,
	folderName string,
	entries *[]exportEntry,
	total *int64,
	seen map[string]bool,
) (int, error) {
	zr, err := zip.OpenReader(snapPath)
	if err != nil {
		return 0, fmt.Errorf("snapshot arsivi okunamadi (%s): %w", filepath.Base(snapPath), err)
	}
	defer zr.Close()

	added := 0
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		norm, vErr := validateZipEntryPath(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(zf.Name), "\\", "/"), "./"))
		if vErr != nil {
			return added, vErr
		}
		base := path.Base(norm)
		if strings.EqualFold(base, "session.lock") || base == "LOCK" {
			continue
		}

		low := strings.ToLower(norm)
		var destZip string
		switch {
		case strings.HasPrefix(low, netherArchiveSubdirName+"/"):
			inner := norm[len(netherArchiveSubdirName)+1:]
			if inner == "" {
				continue
			}
			if strings.HasPrefix(strings.ToLower(inner), "dim-1/") {
				destZip = folderName + "/DIM-1/" + inner[len("dim-1/"):]
			} else {
				destZip = "worldlines/dim_meta/" + nodeID + "/nether/" + inner
			}
		case strings.HasPrefix(low, endArchiveSubdirName+"/"):
			inner := norm[len(endArchiveSubdirName)+1:]
			if inner == "" {
				continue
			}
			if strings.HasPrefix(strings.ToLower(inner), "dim1/") {
				destZip = folderName + "/DIM1/" + inner[len("dim1/"):]
			} else {
				destZip = "worldlines/dim_meta/" + nodeID + "/the_end/" + inner
			}
		default:
			destZip = folderName + "/" + norm
		}

		mode := zf.Mode()
		if mode.Perm() == 0 {
			mode = 0o644
		}
		if addUniqueExportEntry(entries, total, seen, exportEntry{
			srcZipPath:   snapPath,
			srcZipMember: zf.Name,
			zipPath:      destZip,
			size:         int64(zf.UncompressedSize64),
			mode:         mode,
		}) {
			added++
		}
	}
	return added, nil
}

func collectSLWPEntries(inst models.ServerInstance, worldName string) ([]exportEntry, int64, string, string, map[string]string, bool, error) {
	requested := strings.TrimSpace(worldName)
	wName := requested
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

	edition := "java"
	if isBedrock {
		edition = "bedrock"
	}

	var graph models.WorldlineGraph
	useGraph := false
	graphPath := filepath.Join(inst.Path, "worldlines", "graph.json")
	if raw, rErr := os.ReadFile(graphPath); rErr == nil {
		if json.Unmarshal(raw, &graph) == nil && len(graph.Nodes) > 0 {
			if requested == "" || strings.EqualFold(wName, strings.TrimSpace(inst.ActiveWorld)) {
				useGraph = true
			} else {
				for _, n := range graph.Nodes {
					if strings.EqualFold(strings.TrimSpace(n.WorldName), wName) {
						useGraph = true
						break
					}
				}
			}
		}
	}

	var entries []exportEntry
	var total int64
	seen := make(map[string]bool)
	usedFolders := make(map[string]bool)
	worldlineFolders := make(map[string]string)

	if useGraph {
		if requested == "" && strings.TrimSpace(inst.ActiveWorld) == "" {
			for _, n := range graph.Nodes {
				if n.ID == graph.ActiveNodeID && strings.TrimSpace(n.WorldName) != "" {
					wName = strings.TrimSpace(n.WorldName)
					break
				}
			}
		}

		worldFilesAdded := 0
		for _, node := range graph.Nodes {
			folderName := BuildBranchFolderName(node.Name, node.ID, usedFolders)
			worldlineFolders[node.ID] = folderName

			branchWorld := strings.TrimSpace(node.WorldName)
			if branchWorld == "" {
				branchWorld = wName
			}

			snapPath := ""
			if snapBase := filepath.Base(strings.TrimSpace(node.SnapshotFile)); snapBase != "" && snapBase != "." {
				snapPath = filepath.Join(inst.Path, "worldlines", "snapshots", snapBase)
			}
			snapExists := false
			if snapPath != "" {
				if fi, err := os.Stat(snapPath); err == nil && fi.Mode().IsRegular() {
					snapExists = true
				}
			}

			if node.ID == graph.ActiveNodeID || !snapExists {
				cnt, err := collectLiveBranchEntries(inst, branchWorld, node.ID, folderName, isBedrock, &entries, &total, seen)
				if err != nil {
					return nil, 0, wName, edition, nil, false, err
				}
				if cnt == 0 && snapExists {
					cnt, err = collectSnapshotZipBranchEntries(snapPath, node.ID, folderName, &entries, &total, seen)
					if err != nil {
						return nil, 0, wName, edition, nil, false, err
					}
				}
				worldFilesAdded += cnt
			} else {
				cnt, err := collectSnapshotZipBranchEntries(snapPath, node.ID, folderName, &entries, &total, seen)
				if err != nil {
					return nil, 0, wName, edition, nil, false, err
				}
				worldFilesAdded += cnt
			}

			if node.HasThumbnail && strings.TrimSpace(node.ThumbnailFile) != "" {
				thumbBase := filepath.Base(strings.TrimSpace(node.ThumbnailFile))
				thumbAbs := filepath.Join(inst.Path, "worldlines", "thumbs", thumbBase)
				if fi, err := os.Stat(thumbAbs); err == nil && fi.Mode().IsRegular() {
					addUniqueExportEntry(&entries, &total, seen, exportEntry{
						srcPath: thumbAbs,
						zipPath: "worldlines/thumbs/" + thumbBase,
						size:    fi.Size(),
						mode:    fi.Mode(),
					})
				}
			}
		}

		if worldFilesAdded == 0 {
			return nil, 0, wName, edition, nil, false, fmt.Errorf("disa aktarilacak dunya dosyasi bulunamadi (%s)", wName)
		}

		graphBytes, mErr := json.MarshalIndent(graph, "", "  ")
		if mErr != nil {
			return nil, 0, wName, edition, nil, false, mErr
		}
		addUniqueExportEntry(&entries, &total, seen, exportEntry{
			rawBytes: graphBytes,
			zipPath:  "worldlines/graph.json",
			size:     int64(len(graphBytes)),
			mode:     0o644,
		})
		return entries, total, wName, edition, worldlineFolders, true, nil
	}

	// Server has no worldlines/graph.json yet (or user exported a standalone non-active world):
	// export under a clean readable branch folder + generate a 1-node graph.json so it is both Aternos-ready and Line-Graph-ready.
	folderName := BuildBranchFolderName(wName, "world", usedFolders)
	worldlineFolders["wl-root"] = folderName
	cnt, err := collectLiveBranchEntries(inst, wName, "wl-root", folderName, isBedrock, &entries, &total, seen)
	if err != nil {
		return nil, 0, wName, edition, nil, false, err
	}
	if cnt == 0 {
		return nil, 0, wName, edition, nil, false, fmt.Errorf("disa aktarilacak dunya dosyasi bulunamadi (%s)", wName)
	}

	now := time.Now().UTC()
	synthGraph := models.WorldlineGraph{
		ServerID:     inst.ID,
		ActiveNodeID: "wl-root",
		UpdatedAt:    now,
		Nodes: []models.WorldlineNode{
			{
				ID:          "wl-root",
				Name:        wName,
				Divergence:  "1.048596",
				WorldName:   wName,
				AccentColor: "emerald",
				X:           80,
				Y:           160,
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
	}
	graphBytes, mErr := json.MarshalIndent(synthGraph, "", "  ")
	if mErr != nil {
		return nil, 0, wName, edition, nil, false, mErr
	}
	addUniqueExportEntry(&entries, &total, seen, exportEntry{
		rawBytes: graphBytes,
		zipPath:  "worldlines/graph.json",
		size:     int64(len(graphBytes)),
		mode:     0o644,
	})
	return entries, total, wName, edition, worldlineFolders, true, nil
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
		entries          []exportEntry
		total            int64
		wName            string
		edition          string
		worldlineFolders map[string]string
		hasWorldlines    bool
		scanErr          error
	)

	switch pkgType {
	case PackageSLSF:
		entries, total, scanErr = collectSLSFEntries(inst.Path)
	case PackageSLWP:
		entries, total, wName, edition, worldlineFolders, hasWorldlines, scanErr = collectSLWPEntries(inst, worldName)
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
		manifest.HasWorldlines = hasWorldlines
		manifest.WorldlineFolders = worldlineFolders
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

	var cachedZipPath string
	var cachedZR *zip.ReadCloser
	var cachedFiles map[string]*zip.File
	closeCachedZip := func() {
		if cachedZR != nil {
			_ = cachedZR.Close()
			cachedZR = nil
		}
		cachedZipPath = ""
		cachedFiles = nil
	}
	defer closeCachedZip()

	copyStream := func(in io.Reader, dst io.Writer, idx int, zipPath string) error {
		for {
			nr, rErr := in.Read(buf)
			if nr > 0 {
				if _, wErr := dst.Write(buf[:nr]); wErr != nil {
					return wErr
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
						j.ProcessedFiles = idx
						j.CurrentFile = zipPath
						j.Percent = pct
					})
				}
			}
			if rErr == io.EOF {
				return nil
			}
			if rErr != nil {
				return rErr
			}
		}
	}

	for i, entry := range entries {
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &zip.FileHeader{
			Name:     entry.zipPath,
			Method:   zip.Deflate,
			Modified: time.Now(),
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			closeCachedZip()
			_ = zw.Close()
			_ = outFile.Close()
			m.failJob(jobID, err)
			return
		}

		if len(entry.rawBytes) > 0 || (entry.srcPath == "" && entry.srcZipPath == "") {
			if len(entry.rawBytes) > 0 {
				if _, wErr := w.Write(entry.rawBytes); wErr != nil {
					closeCachedZip()
					_ = zw.Close()
					_ = outFile.Close()
					m.failJob(jobID, wErr)
					return
				}
				processedBytes += int64(len(entry.rawBytes))
			}
			continue
		}

		if entry.srcZipPath != "" {
			if cachedZipPath != entry.srcZipPath {
				closeCachedZip()
				zr, zErr := zip.OpenReader(entry.srcZipPath)
				if zErr != nil {
					_ = zw.Close()
					_ = outFile.Close()
					m.failJob(jobID, zErr)
					return
				}
				cachedZR = zr
				cachedZipPath = entry.srcZipPath
				cachedFiles = make(map[string]*zip.File, len(zr.File))
				for _, zf := range zr.File {
					cachedFiles[zf.Name] = zf
				}
			}
			zf, ok := cachedFiles[entry.srcZipMember]
			if !ok {
				closeCachedZip()
				_ = zw.Close()
				_ = outFile.Close()
				m.failJob(jobID, fmt.Errorf("snapshot uyesi bulunamadi: %s", entry.srcZipMember))
				return
			}
			rc, oErr := zf.Open()
			if oErr != nil {
				closeCachedZip()
				_ = zw.Close()
				_ = outFile.Close()
				m.failJob(jobID, oErr)
				return
			}
			cErr := copyStream(rc, w, i, entry.zipPath)
			_ = rc.Close()
			if cErr != nil {
				closeCachedZip()
				_ = zw.Close()
				_ = outFile.Close()
				m.failJob(jobID, cErr)
				return
			}
			continue
		}

		in, err := os.Open(entry.srcPath)
		if err != nil {
			closeCachedZip()
			_ = zw.Close()
			_ = outFile.Close()
			m.failJob(jobID, err)
			return
		}
		cErr := copyStream(in, w, i, entry.zipPath)
		_ = in.Close()
		if cErr != nil {
			closeCachedZip()
			_ = zw.Close()
			_ = outFile.Close()
			m.failJob(jobID, cErr)
			return
		}
	}
	closeCachedZip()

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

		if err := rewriteWorldlineGraphServerID(destDir, id); err != nil {
			m.failJob(jobID, err)
			return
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
		destWorldName, warnings, impErr := m.importSLWPPackage(jobID, zr, manifest, targetInst, customName, buf, &processedBytes, reportProgress)
		if impErr != nil {
			m.failJob(jobID, impErr)
			return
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

type slwpZipEntry struct {
	rel  string
	file *zip.File
}

var slwpAccentPalette = []string{"emerald", "violet", "cyan", "amber", "rose"}

func randomWorldlineNodeID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("wl-%x", time.Now().UnixNano())
	}
	return "wl-" + hex.EncodeToString(b[:])
}

func isValidBranchFolderSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	if strings.ContainsAny(seg, `/\:`) {
		return false
	}
	switch strings.ToLower(seg) {
	case "worldlines", "world_files", "server_files", "template_files", "__macosx", strings.ToLower(ManifestFilename):
		return false
	}
	return true
}

func resolveFolderKey(branchTopFiles map[string][]slwpZipEntry, want string) string {
	if want == "" {
		return ""
	}
	if _, ok := branchTopFiles[want]; ok {
		return want
	}
	for k := range branchTopFiles {
		if strings.EqualFold(k, want) {
			return k
		}
	}
	return ""
}

func dirHasWorldFiles(inst models.ServerInstance, worldName string, isBedrock bool) bool {
	if worldName == "" {
		return false
	}
	var dir string
	if isBedrock {
		dir = filepath.Join(inst.Path, "worlds", worldName)
		if _, err := os.Stat(dir); err != nil {
			dir = filepath.Join(inst.Path, worldName)
		}
	} else {
		dir = filepath.Join(inst.Path, worldName)
	}
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

func copyZipFileEntryBuffered(zf *zip.File, dst io.Writer, buf []byte, onChunk func(int)) error {
	if zf.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("sembolik baglanti arsivde engellendi: %s", zf.Name)
	}
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	for {
		nr, rErr := rc.Read(buf)
		if nr > 0 {
			if _, wErr := dst.Write(buf[:nr]); wErr != nil {
				return wErr
			}
			if onChunk != nil {
				onChunk(nr)
			}
		}
		if rErr == io.EOF {
			return nil
		}
		if rErr != nil {
			return rErr
		}
	}
}

func writeBranchSnapshotZip(
	snapPath string,
	targetEngine models.EngineType,
	branchEntries []slwpZipEntry,
	dimMeta map[string][]slwpZipEntry,
	buf []byte,
	onChunk func(int, string),
) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(snapPath), 0o755); err != nil {
		return 0, err
	}
	tmpZip := snapPath + ".tmp"
	outFile, err := os.Create(tmpZip)
	if err != nil {
		return 0, err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpZip)
		}
	}()

	zw := zip.NewWriter(outFile)
	snapSeen := make(map[string]bool)
	splitDims := usesSplitDimensionDirs(targetEngine)

	writeMember := func(destEntryName string, zf *zip.File) error {
		if destEntryName == "" || snapSeen[destEntryName] {
			return nil
		}
		snapSeen[destEntryName] = true
		mode := zf.Mode()
		if mode.Perm() == 0 {
			mode = 0o644
		}
		hdr := &zip.FileHeader{
			Name:     destEntryName,
			Method:   zip.Deflate,
			Modified: time.Now(),
		}
		hdr.SetMode(mode)
		w, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			return cErr
		}
		return copyZipFileEntryBuffered(zf, w, buf, func(n int) {
			if onChunk != nil {
				onChunk(n, destEntryName)
			}
		})
	}

	for _, item := range branchEntries {
		base := path.Base(item.rel)
		if strings.EqualFold(base, "session.lock") || base == "LOCK" {
			continue
		}
		destName := item.rel
		if splitDims {
			low := strings.ToLower(item.rel)
			switch {
			case strings.HasPrefix(low, "dim-1/"):
				destName = netherArchiveSubdirName + "/DIM-1/" + item.rel[len("dim-1/"):]
			case strings.HasPrefix(low, "dim1/"):
				destName = endArchiveSubdirName + "/DIM1/" + item.rel[len("dim1/"):]
			}
		}
		if err := writeMember(destName, item.file); err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return 0, err
		}
	}

	if splitDims && len(dimMeta) > 0 {
		for _, item := range dimMeta["nether"] {
			base := path.Base(item.rel)
			if strings.EqualFold(base, "session.lock") || base == "LOCK" {
				continue
			}
			if err := writeMember(netherArchiveSubdirName+"/"+item.rel, item.file); err != nil {
				_ = zw.Close()
				_ = outFile.Close()
				return 0, err
			}
		}
		for _, item := range dimMeta["the_end"] {
			base := path.Base(item.rel)
			if strings.EqualFold(base, "session.lock") || base == "LOCK" {
				continue
			}
			if err := writeMember(endArchiveSubdirName+"/"+item.rel, item.file); err != nil {
				_ = zw.Close()
				_ = outFile.Close()
				return 0, err
			}
		}
	}

	closeZipErr := zw.Close()
	closeFileErr := outFile.Close()
	if closeZipErr != nil {
		return 0, closeZipErr
	}
	if closeFileErr != nil {
		return 0, closeFileErr
	}
	if err := os.Rename(tmpZip, snapPath); err != nil {
		_ = os.Remove(snapPath)
		if rErr := os.Rename(tmpZip, snapPath); rErr != nil {
			return 0, rErr
		}
	}
	cleanupTmp = false
	info, err := os.Stat(snapPath)
	if err != nil {
		return 0, nil
	}
	return info.Size(), nil
}

func extractActiveBranchLive(
	targetInst models.ServerInstance,
	destWorldName string,
	targetIsBedrock bool,
	branchEntries []slwpZipEntry,
	dimMeta map[string][]slwpZipEntry,
	buf []byte,
	onChunk func(int, string),
) error {
	cleanInstRoot := filepath.Clean(targetInst.Path)
	cleanInstPrefix := cleanInstRoot + string(os.PathSeparator)
	splitDims := !targetIsBedrock && usesSplitDimensionDirs(targetInst.Engine)
	written := make(map[string]bool)

	extractTo := func(subDir, innerRel string, zf *zip.File) error {
		if innerRel == "" {
			return nil
		}
		base := path.Base(innerRel)
		if strings.EqualFold(base, "session.lock") || base == "LOCK" {
			return nil
		}
		destPath := filepath.Clean(filepath.Join(cleanInstRoot, subDir, filepath.FromSlash(innerRel)))
		if !strings.HasPrefix(destPath, cleanInstPrefix) {
			return fmt.Errorf("guvenlik hatasi (zip-slip engellendi): %s", zf.Name)
		}
		if written[destPath] {
			return nil
		}
		written[destPath] = true
		return extractZipFileBuffered(zf, destPath, buf, func(n int) {
			if onChunk != nil {
				onChunk(n, innerRel)
			}
		})
	}

	for _, item := range branchEntries {
		innerRel := item.rel
		var subDir string
		switch {
		case targetIsBedrock:
			subDir = filepath.Join("worlds", destWorldName)
		case splitDims && strings.HasPrefix(strings.ToLower(innerRel), "dim-1/"):
			subDir = destWorldName + "_nether"
			innerRel = "DIM-1/" + innerRel[len("dim-1/"):]
		case splitDims && strings.HasPrefix(strings.ToLower(innerRel), "dim1/"):
			subDir = destWorldName + "_the_end"
			innerRel = "DIM1/" + innerRel[len("dim1/"):]
		default:
			subDir = destWorldName
		}
		if err := extractTo(subDir, innerRel, item.file); err != nil {
			return err
		}
	}

	if splitDims && len(dimMeta) > 0 {
		for _, item := range dimMeta["nether"] {
			if err := extractTo(destWorldName+"_nether", item.rel, item.file); err != nil {
				return err
			}
		}
		for _, item := range dimMeta["the_end"] {
			if err := extractTo(destWorldName+"_the_end", item.rel, item.file); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) importSLWPLegacyWorldFiles(
	zr *zip.ReadCloser,
	targetInst models.ServerInstance,
	destWorldName string,
	targetIsBedrock bool,
	buf []byte,
	processedBytes *int64,
	reportProgress func(int, string),
) error {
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
			return fmt.Errorf("guvenlik hatasi (zip-slip engellendi): %s", f.Name)
		}
		if err := extractZipFileBuffered(f, destPath, buf, func(n int) {
			*processedBytes += int64(n)
			reportProgress(idx, innerRel)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) importSLWPPackage(
	jobID string,
	zr *zip.ReadCloser,
	manifest PackageManifest,
	targetInst models.ServerInstance,
	customName string,
	buf []byte,
	processedBytes *int64,
	reportProgress func(int, string),
) (string, []string, error) {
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

	var (
		graphFile            *zip.File
		hasLegacyWorldFiles  bool
		branchTopFiles       = make(map[string][]slwpZipEntry)
		discoveredWorldRoots = make(map[string]bool)
		thumbFiles           = make(map[string]*zip.File)
		thumbFilesLower      = make(map[string]*zip.File)
		dimMetaFiles         = make(map[string]map[string][]slwpZipEntry)
	)

	for _, f := range zr.File {
		normName, vErr := validateZipEntryPath(f.Name)
		if vErr != nil {
			return "", warnings, vErr
		}
		normName = strings.TrimPrefix(normName, "./")
		if normName == "" || normName == ManifestFilename || f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return "", warnings, fmt.Errorf("sembolik baglanti arsivde engellendi: %s", f.Name)
		}

		low := strings.ToLower(normName)
		switch {
		case low == "worldlines/graph.json":
			graphFile = f
		case strings.HasPrefix(low, "world_files/"):
			hasLegacyWorldFiles = true
		case strings.HasPrefix(low, "worldlines/thumbs/"):
			base := path.Base(normName)
			if base != "" && base != "." {
				thumbFiles[base] = f
				thumbFilesLower[strings.ToLower(base)] = f
			}
		case strings.HasPrefix(low, "worldlines/dim_meta/"):
			rest := normName[len("worldlines/dim_meta/"):]
			parts := strings.SplitN(rest, "/", 3)
			if len(parts) == 3 && parts[0] != "" && (parts[1] == "nether" || parts[1] == "the_end") && parts[2] != "" {
				if dimMetaFiles[parts[0]] == nil {
					dimMetaFiles[parts[0]] = make(map[string][]slwpZipEntry)
				}
				dimMetaFiles[parts[0]][parts[1]] = append(dimMetaFiles[parts[0]][parts[1]], slwpZipEntry{
					rel:  parts[2],
					file: f,
				})
			}
		case strings.HasPrefix(low, "worldlines/") || strings.HasPrefix(low, "__macosx/") ||
			strings.HasPrefix(low, "server_files/") || strings.HasPrefix(low, "template_files/"):
			continue
		default:
			slashIdx := strings.IndexByte(normName, '/')
			if slashIdx <= 0 {
				continue
			}
			topSeg := normName[:slashIdx]
			innerRel := normName[slashIdx+1:]
			if !isValidBranchFolderSegment(topSeg) || innerRel == "" {
				continue
			}
			branchTopFiles[topSeg] = append(branchTopFiles[topSeg], slwpZipEntry{
				rel:  innerRel,
				file: f,
			})
			if strings.EqualFold(innerRel, "level.dat") || strings.EqualFold(innerRel, "levelname.txt") {
				discoveredWorldRoots[topSeg] = true
			}
		}
	}

	// 1. Legacy .slwp fallback (world_files/...)
	if graphFile == nil && hasLegacyWorldFiles {
		if err := m.importSLWPLegacyWorldFiles(zr, targetInst, destWorldName, targetIsBedrock, buf, processedBytes, reportProgress); err != nil {
			return "", warnings, err
		}
		return destWorldName, warnings, nil
	}

	var (
		importedGraph models.WorldlineGraph
		folderMap     = make(map[string]string)
	)

	if graphFile != nil {
		grc, err := graphFile.Open()
		if err != nil {
			return "", warnings, err
		}
		gRaw, rErr := io.ReadAll(io.LimitReader(grc, maxManifestSizeByte))
		_ = grc.Close()
		if rErr != nil {
			return "", warnings, rErr
		}
		if err := json.Unmarshal(gRaw, &importedGraph); err != nil {
			return "", warnings, fmt.Errorf("worldlines/graph.json hatali: %w", err)
		}
		if len(importedGraph.Nodes) == 0 {
			return "", warnings, errors.New("worldlines/graph.json icinde dugum bulunamadi")
		}
		fallbackUsed := make(map[string]bool)
		for _, node := range importedGraph.Nodes {
			var resolved string
			if candidate, ok := manifest.WorldlineFolders[node.ID]; ok && isValidBranchFolderSegment(candidate) {
				resolved = resolveFolderKey(branchTopFiles, candidate)
			}
			if resolved == "" {
				gen := BuildBranchFolderName(node.Name, node.ID, fallbackUsed)
				resolved = resolveFolderKey(branchTopFiles, gen)
			}
			if resolved == "" && isValidBranchFolderSegment(strings.TrimSpace(node.Name)) {
				resolved = resolveFolderKey(branchTopFiles, strings.TrimSpace(node.Name))
			}
			if resolved == "" && len(importedGraph.Nodes) == 1 && len(branchTopFiles) == 1 {
				for k := range branchTopFiles {
					resolved = k
				}
			}
			folderMap[node.ID] = resolved
		}
	} else if len(discoveredWorldRoots) > 0 {
		// Auto-discover world folders when archive contains per-branch folders without graph.json
		folders := make([]string, 0, len(discoveredWorldRoots))
		for k := range discoveredWorldRoots {
			folders = append(folders, k)
		}
		sort.Strings(folders)
		now := time.Now().UTC()
		importedGraph = models.WorldlineGraph{UpdatedAt: now}
		for i, fName := range folders {
			nid := fmt.Sprintf("wl-import-%d", i+1)
			parentID := ""
			if i > 0 {
				parentID = fmt.Sprintf("wl-import-%d", i)
			}
			importedGraph.Nodes = append(importedGraph.Nodes, models.WorldlineNode{
				ID:          nid,
				ParentID:    parentID,
				Name:        fName,
				Divergence:  fmt.Sprintf("1.%06d", 104859+i*1117),
				AccentColor: slwpAccentPalette[i%len(slwpAccentPalette)],
				X:           80 + float64(i)*290,
				Y:           160,
				CreatedAt:   now,
				UpdatedAt:   now,
			})
			folderMap[nid] = fName
		}
		importedGraph.ActiveNodeID = importedGraph.Nodes[0].ID
	} else {
		return "", warnings, errors.New("paket icinde gecerli dunya klasoru veya worldlines/graph.json bulunamadi")
	}

	importedActiveID := importedGraph.ActiveNodeID
	hasValidActive := false
	for _, n := range importedGraph.Nodes {
		if n.ID == importedActiveID {
			hasValidActive = true
			break
		}
	}
	if !hasValidActive {
		importedActiveID = importedGraph.Nodes[0].ID
	}

	// Determine whether target server already has an existing world or non-placeholder Line-Graph.
	existingActiveWorld := strings.TrimSpace(targetInst.ActiveWorld)
	if existingActiveWorld == "" {
		if targetIsBedrock {
			existingActiveWorld = "Bedrock level"
		} else {
			existingActiveWorld = "world"
		}
	}
	hasExistingLiveWorld := dirHasWorldFiles(targetInst, existingActiveWorld, targetIsBedrock)
	var existingGraph models.WorldlineGraph
	hasExistingGraphFile := false
	if raw, err := os.ReadFile(filepath.Join(targetInst.Path, "worldlines", "graph.json")); err == nil {
		if json.Unmarshal(raw, &existingGraph) == nil && len(existingGraph.Nodes) > 0 {
			hasExistingGraphFile = true
		}
	}
	hasNonPlaceholderGraph := hasExistingGraphFile && (len(existingGraph.Nodes) > 1 || strings.TrimSpace(existingGraph.Nodes[0].SnapshotFile) != "")
	isExistingTarget := hasExistingLiveWorld || hasNonPlaceholderGraph

	now := time.Now().UTC()
	var finalGraph models.WorldlineGraph
	existingIDs := make(map[string]bool)
	offsetY := 0.0

	if isExistingTarget {
		if !hasExistingGraphFile {
			existingGraph = models.WorldlineGraph{
				ServerID:     targetInst.ID,
				ActiveNodeID: "wl-root",
				UpdatedAt:    now,
				Nodes: []models.WorldlineNode{
					{
						ID:          "wl-root",
						Name:        "Alpha — Prime",
						Divergence:  "1.048596",
						WorldName:   existingActiveWorld,
						AccentColor: "emerald",
						X:           80,
						Y:           160,
						CreatedAt:   now,
						UpdatedAt:   now,
					},
				},
			}
		}
		maxExistingY := 160.0
		for i, n := range existingGraph.Nodes {
			existingIDs[n.ID] = true
			if i == 0 || n.Y > maxExistingY {
				maxExistingY = n.Y
			}
		}
		minImportedY := importedGraph.Nodes[0].Y
		for _, n := range importedGraph.Nodes {
			if n.Y < minImportedY {
				minImportedY = n.Y
			}
		}
		offsetY = maxExistingY + 230 - minImportedY
		finalGraph = existingGraph
		finalGraph.ServerID = targetInst.ID
		finalGraph.UpdatedAt = now
	} else {
		finalGraph = models.WorldlineGraph{
			ServerID:  targetInst.ID,
			UpdatedAt: now,
		}
	}

	idMap := make(map[string]string, len(importedGraph.Nodes))
	for _, n := range importedGraph.Nodes {
		newID := n.ID
		if newID == "" || existingIDs[newID] {
			newID = randomWorldlineNodeID()
			for existingIDs[newID] {
				newID = randomWorldlineNodeID()
			}
		}
		existingIDs[newID] = true
		idMap[n.ID] = newID
	}

	snapDir := filepath.Join(targetInst.Path, "worldlines", "snapshots")
	thumbsDir := filepath.Join(targetInst.Path, "worldlines", "thumbs")
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		return "", warnings, err
	}
	if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
		return "", warnings, err
	}

	cleanThumbsRoot := filepath.Clean(thumbsDir)
	cleanThumbsPrefix := cleanThumbsRoot + string(os.PathSeparator)

	for i, origNode := range importedGraph.Nodes {
		newID := idMap[origNode.ID]
		remapped := origNode
		remapped.ID = newID
		if origNode.ParentID != "" {
			remapped.ParentID = idMap[origNode.ParentID]
		}
		remapped.WorldName = destWorldName
		remapped.Y = origNode.Y + offsetY

		folderKey := folderMap[origNode.ID]
		snapFile := newID + ".zip"
		snapAbs := filepath.Join(snapDir, snapFile)
		snapSize, sErr := writeBranchSnapshotZip(
			snapAbs,
			targetInst.Engine,
			branchTopFiles[folderKey],
			dimMetaFiles[origNode.ID],
			buf,
			func(n int, rel string) {
				*processedBytes += int64(n)
				reportProgress(i, rel)
			},
		)
		if sErr != nil {
			return "", warnings, sErr
		}
		remapped.SnapshotFile = snapFile
		remapped.SizeBytes = snapSize

		// Extract thumbnail if bundled
		thumbExtracted := false
		if origNode.HasThumbnail && strings.TrimSpace(origNode.ThumbnailFile) != "" {
			thumbBase := path.Base(strings.ReplaceAll(strings.TrimSpace(origNode.ThumbnailFile), "\\", "/"))
			zf := thumbFiles[thumbBase]
			if zf == nil {
				zf = thumbFilesLower[strings.ToLower(thumbBase)]
			}
			if zf != nil {
				ext := strings.ToLower(path.Ext(thumbBase))
				if ext == "" {
					ext = ".png"
				}
				destThumbName := newID + ext
				destThumbPath := filepath.Clean(filepath.Join(cleanThumbsRoot, destThumbName))
				if strings.HasPrefix(destThumbPath, cleanThumbsPrefix) {
					if err := extractZipFileBuffered(zf, destThumbPath, buf, func(n int) {
						*processedBytes += int64(n)
					}); err == nil {
						remapped.HasThumbnail = true
						remapped.ThumbnailFile = destThumbName
						thumbExtracted = true
					}
				}
			}
		}
		if !thumbExtracted {
			remapped.HasThumbnail = false
			remapped.ThumbnailFile = ""
		}

		finalGraph.Nodes = append(finalGraph.Nodes, remapped)
	}

	// Extract active imported branch directly into destWorldName
	activeFolder := folderMap[importedActiveID]
	if err := extractActiveBranchLive(
		targetInst,
		destWorldName,
		targetIsBedrock,
		branchTopFiles[activeFolder],
		dimMetaFiles[importedActiveID],
		buf,
		func(n int, rel string) {
			*processedBytes += int64(n)
			reportProgress(len(importedGraph.Nodes), rel)
		},
	); err != nil {
		return "", warnings, err
	}

	if !isExistingTarget {
		finalGraph.ActiveNodeID = idMap[importedActiveID]
		targetInst.ActiveWorld = destWorldName
		if err := m.store.SaveInstance(targetInst); err != nil {
			return "", warnings, err
		}
		if props, pErr := engine.ReadProperties(targetInst.Path); pErr == nil {
			if _, hasLevel := props["level-name"]; hasLevel && strings.TrimSpace(props["level-name"]) != destWorldName {
				props["level-name"] = destWorldName
				_ = engine.WriteProperties(targetInst.Path, props)
			}
		}
	}

	if err := writeWorldlineGraphAtomic(targetInst.Path, finalGraph); err != nil {
		return "", warnings, err
	}

	return destWorldName, warnings, nil
}
