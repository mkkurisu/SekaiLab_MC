package worlds

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
)

const (
	worldlineRootID         = "wl-root"
	maxWorldlineThumbBytes  = 8 * 1024 * 1024
	maxWorldlineThumbWidth  = 640
	netherArchiveSubdirName = "__sekailab_nether"
	endArchiveSubdirName    = "__sekailab_the_end"
)

var (
	worldlineLocks     sync.Map
	worldlineAccents   = []string{"emerald", "violet", "cyan", "amber", "rose"}
)

// CreateWorldlineOpts configures creating a new branch on a server's Worldline graph.
type CreateWorldlineOpts struct {
	ParentID    string
	Name        string
	Note        string
	Divergence  string
	AccentColor string
	SwitchToNew *bool
	X           float64
	Y           float64
}

// WorldlineNodePatch updates editable attributes on an existing Worldline node.
type WorldlineNodePatch struct {
	Name        *string
	Note        *string
	Divergence  *string
	AccentColor *string
	ParentID    *string
}

func getWorldlineMutex(instPath string) *sync.Mutex {
	key := filepath.Clean(instPath)
	if v, ok := worldlineLocks.Load(key); ok {
		return v.(*sync.Mutex)
	}
	mu := &sync.Mutex{}
	actual, _ := worldlineLocks.LoadOrStore(key, mu)
	return actual.(*sync.Mutex)
}

func worldlineBaseDir(inst models.ServerInstance) string {
	return filepath.Join(inst.Path, "worldlines")
}

func worldlineGraphPath(inst models.ServerInstance) string {
	return filepath.Join(worldlineBaseDir(inst), "graph.json")
}

func worldlineSnapshotsDir(inst models.ServerInstance) string {
	return filepath.Join(worldlineBaseDir(inst), "snapshots")
}

func worldlineThumbsDir(inst models.ServerInstance) string {
	return filepath.Join(worldlineBaseDir(inst), "thumbs")
}

func resolveActiveWorldName(inst models.ServerInstance) string {
	var name string
	if _, err := os.Stat(filepath.Join(inst.Path, "server.properties")); err == nil {
		if props, pErr := engine.ReadProperties(inst.Path); pErr == nil {
			name = strings.TrimSpace(props["level-name"])
		}
	}
	if name == "" {
		name = strings.TrimSpace(inst.ActiveWorld)
	}
	if name == "" {
		if inst.Engine == models.EngineBDS {
			name = "Bedrock level"
		} else {
			name = "world"
		}
	}
	sanitized := sanitizeWorldName(name)
	if sanitized == "" {
		return "world"
	}
	return sanitized
}

func worldTotalSizeBytes(inst models.ServerInstance, worldName string) int64 {
	total := dirSize(resolveWorldDir(inst, worldName))
	if !usesWorldsSubdir(inst.Engine) {
		total += dirSize(filepath.Join(inst.Path, worldName+"_nether"))
		total += dirSize(filepath.Join(inst.Path, worldName+"_the_end"))
	}
	return total
}

func writeWorldlineGraphAtomic(inst models.ServerInstance, graph models.WorldlineGraph) error {
	base := worldlineBaseDir(inst)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(worldlineSnapshotsDir(inst), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(worldlineThumbsDir(inst), 0o755); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return err
	}
	target := worldlineGraphPath(inst)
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

func readWorldlineGraphLocked(inst models.ServerInstance) (models.WorldlineGraph, bool, error) {
	path := worldlineGraphPath(inst)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return models.WorldlineGraph{}, false, nil
		}
		return models.WorldlineGraph{}, false, err
	}
	var graph models.WorldlineGraph
	if err := json.Unmarshal(raw, &graph); err != nil {
		return models.WorldlineGraph{}, false, err
	}
	if graph.ServerID == "" {
		graph.ServerID = inst.ID
	}
	if len(graph.Nodes) == 0 {
		return models.WorldlineGraph{}, false, nil
	}
	return graph, true, nil
}

func ensureWorldlineGraphLocked(inst models.ServerInstance) (models.WorldlineGraph, error) {
	graph, exists, err := readWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}
	if exists {
		return graph, nil
	}

	now := time.Now().UTC()
	activeWorld := resolveActiveWorldName(inst)
	thumbFile, thumbSource, hasThumb := captureWorldThumbnail(inst, worldlineRootID, activeWorld)
	root := models.WorldlineNode{
		ID:              worldlineRootID,
		Name:            "Alpha — Prime",
		Divergence:      "1.048596",
		WorldName:       activeWorld,
		SizeBytes:       worldTotalSizeBytes(inst, activeWorld),
		HasThumbnail:    hasThumb,
		ThumbnailSource: thumbSource,
		ThumbnailFile:   thumbFile,
		AccentColor:     "emerald",
		X:               80,
		Y:               160,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	graph = models.WorldlineGraph{
		ServerID:     inst.ID,
		ActiveNodeID: worldlineRootID,
		Nodes:        []models.WorldlineNode{root},
		UpdatedAt:    now,
	}
	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, err
	}
	return graph, nil
}

// LoadWorldlineGraph returns the server's Worldline graph, auto-bootstrapping an Alpha root node on first access.
func LoadWorldlineGraph(inst models.ServerInstance) (models.WorldlineGraph, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()
	return ensureWorldlineGraphLocked(inst)
}

func randomHexID(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func generateDivergence(existing map[string]bool, parentDiv string, seed string) string {
	parentDiv = strings.TrimSpace(parentDiv)
	major := 1
	frac := 130426
	if dot := strings.IndexByte(parentDiv, '.'); dot >= 0 {
		if parentDiv[:dot] == "0" {
			major = 0
		}
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(parentDiv + "|" + seed))
	sum := h.Sum32()
	// Alternate or evolve attractor field realistically across branches while remaining deterministic per seed
	if (sum & 1) == 1 {
		major = 1 - major
	}
	frac = int(sum % 999999)
	if frac == 0 {
		frac = 104859
	}

	for attempt := 0; attempt < 256; attempt++ {
		cand := fmt.Sprintf("%d.%06d", major, (frac+attempt*7919)%1000000)
		if !existing[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%d.%06d", major, time.Now().UnixNano()%1000000)
}

func normalizeAccentColor(c string, fallbackIdx int) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "emerald", "violet", "cyan", "amber", "rose":
		return strings.ToLower(strings.TrimSpace(c))
	}
	if fallbackIdx < 0 {
		fallbackIdx = -fallbackIdx
	}
	return worldlineAccents[fallbackIdx%len(worldlineAccents)]
}

func captureWorldThumbnail(inst models.ServerInstance, nodeID, worldName string) (thumbFile, source string, ok bool) {
	worldDir := resolveWorldDir(inst, worldName)
	type candidate struct {
		path   string
		source string
	}
	candidates := []candidate{
		{filepath.Join(worldDir, "world_icon.jpeg"), "world_icon"},
		{filepath.Join(worldDir, "world_icon.jpg"), "world_icon"},
		{filepath.Join(worldDir, "world_icon.png"), "world_icon"},
		{filepath.Join(worldDir, "icon.png"), "world_icon"},
		{filepath.Join(inst.Path, "server-icon.png"), "server_icon"},
	}

	var matched candidate
	var data []byte
	for _, c := range candidates {
		raw, err := os.ReadFile(c.path)
		if err != nil || len(raw) == 0 || len(raw) > maxWorldlineThumbBytes {
			continue
		}
		matched = c
		data = raw
		break
	}

	var ext string
	if len(data) > 0 {
		ext = strings.ToLower(filepath.Ext(matched.path))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
			ext = ".png"
		}
		source = matched.source
	} else {
		// Try real terrain map rendering from Java Anvil .mca region files first
		if mapPNG, mapOK := RenderJavaWorldMapPNG(worldDir); mapOK && len(mapPNG) > 0 {
			data = mapPNG
			ext = ".png"
			source = "world_map"
		} else if info, statErr := os.Stat(worldDir); statErr == nil && info.IsDir() {
			// World folder exists (e.g. BDS without world_icon.jpeg or freshly created empty world): render deterministic biome map preview
			if fbPNG, fbErr := RenderFallbackWorldPreviewPNG(worldName, inst.SpawnBiome); fbErr == nil && len(fbPNG) > 0 {
				data = fbPNG
				ext = ".png"
				source = "world_map"
			}
		}
	}

	if len(data) == 0 {
		return "", "", false
	}

	filename := nodeID + ext
	if err := os.MkdirAll(worldlineThumbsDir(inst), 0o755); err != nil {
		return "", "", false
	}
	dest := filepath.Join(worldlineThumbsDir(inst), filename)
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return "", "", false
	}
	return filename, source, true
}

func copyThumbnailFile(inst models.ServerInstance, srcFilename, destNodeID string) (string, bool) {
	if srcFilename == "" {
		return "", false
	}
	cleanSrc := filepath.Base(srcFilename)
	raw, err := os.ReadFile(filepath.Join(worldlineThumbsDir(inst), cleanSrc))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(cleanSrc))
	if ext == "" {
		ext = ".png"
	}
	destName := destNodeID + ext
	if err := os.MkdirAll(worldlineThumbsDir(inst), 0o755); err != nil {
		return "", false
	}
	if err := os.WriteFile(filepath.Join(worldlineThumbsDir(inst), destName), raw, 0o644); err != nil {
		return "", false
	}
	return destName, true
}

func removeThumbnailIfExists(inst models.ServerInstance, thumbFile string) {
	if thumbFile == "" {
		return
	}
	_ = os.Remove(filepath.Join(worldlineThumbsDir(inst), filepath.Base(thumbFile)))
}

func zipDirWithPrefix(zw *zip.Writer, srcDir, prefix string) error {
	if _, err := os.Stat(srcDir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if strings.EqualFold(base, "session.lock") || base == "LOCK" {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		zipRel := filepath.ToSlash(rel)
		if prefix != "" {
			zipRel = prefix + "/" + zipRel
		}
		w, err := zw.Create(zipRel)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, f)
		_ = f.Close()
		return copyErr
	})
}

func zipWorldSnapshot(inst models.ServerInstance, worldName, destZip string) error {
	worldName = sanitizeWorldName(worldName)
	if worldName == "" {
		return fmt.Errorf("gecersiz dunya adi")
	}
	if err := os.MkdirAll(filepath.Dir(destZip), 0o755); err != nil {
		return err
	}
	tmpZip := destZip + ".tmp"
	outFile, err := os.Create(tmpZip)
	if err != nil {
		return err
	}

	zw := zip.NewWriter(outFile)
	srcDir := resolveWorldDir(inst, worldName)

	var zipErr error
	if _, statErr := os.Stat(srcDir); statErr == nil {
		zipErr = zipDirWithPrefix(zw, srcDir, "")
		if zipErr == nil && !usesWorldsSubdir(inst.Engine) {
			netherDir := filepath.Join(inst.Path, worldName+"_nether")
			if err := zipDirWithPrefix(zw, netherDir, netherArchiveSubdirName); err != nil {
				zipErr = err
			}
			endDir := filepath.Join(inst.Path, worldName+"_the_end")
			if zipErr == nil {
				if err := zipDirWithPrefix(zw, endDir, endArchiveSubdirName); err != nil {
					zipErr = err
				}
			}
		}
	}

	closeZipErr := zw.Close()
	closeFileErr := outFile.Close()
	if zipErr != nil {
		_ = os.Remove(tmpZip)
		return zipErr
	}
	if closeZipErr != nil {
		_ = os.Remove(tmpZip)
		return closeZipErr
	}
	if closeFileErr != nil {
		_ = os.Remove(tmpZip)
		return closeFileErr
	}

	if err := os.Rename(tmpZip, destZip); err != nil {
		_ = os.Remove(destZip)
		if rErr := os.Rename(tmpZip, destZip); rErr != nil {
			_ = os.Remove(tmpZip)
			return rErr
		}
	}
	return nil
}

func restoreWorldSnapshot(inst models.ServerInstance, worldName, srcZip string) error {
	worldName = sanitizeWorldName(worldName)
	if worldName == "" {
		return fmt.Errorf("gecersiz dunya adi")
	}
	if _, err := os.Stat(srcZip); err != nil {
		return fmt.Errorf("snapshot dosyasi bulunamadi: %w", err)
	}

	stageDir, err := os.MkdirTemp("", "sekailab-wl-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	if err := ExtractZipSafe(srcZip, stageDir); err != nil {
		return err
	}

	stageNether := filepath.Join(stageDir, netherArchiveSubdirName)
	stageEnd := filepath.Join(stageDir, endArchiveSubdirName)

	if !usesWorldsSubdir(inst.Engine) {
		targetNether := filepath.Join(inst.Path, worldName+"_nether")
		_ = os.RemoveAll(targetNether)
		if info, err := os.Stat(stageNether); err == nil && info.IsDir() {
			if err := moveOrCopyDir(stageNether, targetNether); err != nil {
				return err
			}
		}
		_ = os.RemoveAll(stageNether)

		targetEnd := filepath.Join(inst.Path, worldName+"_the_end")
		_ = os.RemoveAll(targetEnd)
		if info, err := os.Stat(stageEnd); err == nil && info.IsDir() {
			if err := moveOrCopyDir(stageEnd, targetEnd); err != nil {
				return err
			}
		}
		_ = os.RemoveAll(stageEnd)
	} else {
		_ = os.RemoveAll(stageNether)
		_ = os.RemoveAll(stageEnd)
	}

	destDir := resolveWorldDir(inst, worldName)
	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(destDir)
	return copyDir(stageDir, destDir)
}

func moveOrCopyDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return copyDir(src, dst)
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// CreateWorldlineBranch creates a new branching Worldline node from an existing parent node (or current active node).
func CreateWorldlineBranch(inst models.ServerInstance, opts CreateWorldlineOpts) (models.WorldlineGraph, models.WorldlineNode, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, models.WorldlineNode{}, err
	}

	parentID := strings.TrimSpace(opts.ParentID)
	if parentID == "" {
		parentID = graph.ActiveNodeID
	}
	parentIdx := -1
	existingDiv := make(map[string]bool, len(graph.Nodes))
	siblingCount := 0
	for i := range graph.Nodes {
		existingDiv[graph.Nodes[i].Divergence] = true
		if graph.Nodes[i].ID == parentID {
			parentIdx = i
		}
		if graph.Nodes[i].ParentID == parentID {
			siblingCount++
		}
	}
	if parentIdx < 0 {
		return models.WorldlineGraph{}, models.WorldlineNode{}, fmt.Errorf("kaynak dunya cizgisi bulunamadi: %s", parentID)
	}

	parent := &graph.Nodes[parentIdx]
	newID := "wl-" + randomHexID(4)
	snapFile := newID + ".zip"
	snapDir := worldlineSnapshotsDir(inst)
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		return models.WorldlineGraph{}, models.WorldlineNode{}, err
	}
	newSnapPath := filepath.Join(snapDir, snapFile)

	worldName := strings.TrimSpace(parent.WorldName)
	if worldName == "" {
		worldName = resolveActiveWorldName(inst)
	}

	now := time.Now().UTC()
	var thumbFile, thumbSource string
	var hasThumb bool

	branchingFromActive := parent.ID == graph.ActiveNodeID
	if branchingFromActive {
		liveWorld := resolveActiveWorldName(inst)
		worldName = liveWorld
		if parent.SnapshotFile == "" {
			parentSnap := parent.ID + ".zip"
			parentSnapPath := filepath.Join(snapDir, parentSnap)
			if err := zipWorldSnapshot(inst, liveWorld, parentSnapPath); err != nil {
				return models.WorldlineGraph{}, models.WorldlineNode{}, err
			}
			if err := copyFile(parentSnapPath, newSnapPath); err != nil {
				return models.WorldlineGraph{}, models.WorldlineNode{}, err
			}
			if info, sErr := os.Stat(parentSnapPath); sErr == nil {
				parent.SizeBytes = info.Size()
			}
			parent.SnapshotFile = parentSnap
			parent.UpdatedAt = now
			if !parent.HasThumbnail {
				if tf, ts, ok := captureWorldThumbnail(inst, parent.ID, liveWorld); ok {
					parent.ThumbnailFile = tf
					parent.ThumbnailSource = ts
					parent.HasThumbnail = true
				}
			}
		} else {
			if err := zipWorldSnapshot(inst, liveWorld, newSnapPath); err != nil {
				return models.WorldlineGraph{}, models.WorldlineNode{}, err
			}
		}
		thumbFile, thumbSource, hasThumb = captureWorldThumbnail(inst, newID, liveWorld)
	} else if parent.SnapshotFile != "" {
		parentSnapPath := filepath.Join(snapDir, filepath.Base(parent.SnapshotFile))
		if _, statErr := os.Stat(parentSnapPath); statErr == nil {
			if err := copyFile(parentSnapPath, newSnapPath); err != nil {
				return models.WorldlineGraph{}, models.WorldlineNode{}, err
			}
		} else if err := zipWorldSnapshot(inst, worldName, newSnapPath); err != nil {
			return models.WorldlineGraph{}, models.WorldlineNode{}, err
		}
		if parent.HasThumbnail && parent.ThumbnailFile != "" {
			if copied, ok := copyThumbnailFile(inst, parent.ThumbnailFile, newID); ok {
				thumbFile = copied
				thumbSource = parent.ThumbnailSource
				hasThumb = true
			}
		}
	} else {
		if err := zipWorldSnapshot(inst, worldName, newSnapPath); err != nil {
			return models.WorldlineGraph{}, models.WorldlineNode{}, err
		}
		thumbFile, thumbSource, hasThumb = captureWorldThumbnail(inst, newID, worldName)
	}

	snapSize := int64(0)
	if info, err := os.Stat(newSnapPath); err == nil {
		snapSize = info.Size()
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = fmt.Sprintf("Worldline #%d", len(graph.Nodes)+1)
	}

	div := strings.TrimSpace(opts.Divergence)
	if div == "" {
		div = generateDivergence(existingDiv, parent.Divergence, name+"|"+newID)
	}

	posX, posY := opts.X, opts.Y
	if posX == 0 && posY == 0 {
		posX = parent.X + 290
		posY = math.Max(24, parent.Y+float64(siblingCount)*185)
	}

	node := models.WorldlineNode{
		ID:              newID,
		ParentID:        parent.ID,
		Name:            name,
		Note:            strings.TrimSpace(opts.Note),
		Divergence:      div,
		WorldName:       worldName,
		SnapshotFile:    snapFile,
		SizeBytes:       snapSize,
		HasThumbnail:    hasThumb,
		ThumbnailSource: thumbSource,
		ThumbnailFile:   thumbFile,
		AccentColor:     normalizeAccentColor(opts.AccentColor, len(graph.Nodes)),
		X:               posX,
		Y:               posY,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	graph.Nodes = append(graph.Nodes, node)
	switchToNew := branchingFromActive
	if opts.SwitchToNew != nil {
		switchToNew = *opts.SwitchToNew
	}
	if switchToNew && branchingFromActive {
		graph.ActiveNodeID = node.ID
	}
	graph.UpdatedAt = now

	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, models.WorldlineNode{}, err
	}
	return graph, node, nil
}

// CreateWorldlineFromLive snapshots the currently running world into a new Worldline checkpoint node.
func CreateWorldlineFromLive(inst models.ServerInstance, name string) (models.WorldlineNode, error) {
	switchToNew := true
	_, node, err := CreateWorldlineBranch(inst, CreateWorldlineOpts{
		Name:        strings.TrimSpace(name),
		SwitchToNew: &switchToNew,
	})
	return node, err
}

// SwitchWorldline rewinds or jumps the server's active world state to targetNodeID.
func SwitchWorldline(inst models.ServerInstance, targetNodeID string, autoSaveCurrent bool) (models.WorldlineGraph, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}

	targetIdx := -1
	activeIdx := -1
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == targetNodeID {
			targetIdx = i
		}
		if graph.Nodes[i].ID == graph.ActiveNodeID {
			activeIdx = i
		}
	}
	if targetIdx < 0 {
		return models.WorldlineGraph{}, fmt.Errorf("dunya cizgisi bulunamadi: %s", targetNodeID)
	}
	if targetNodeID == graph.ActiveNodeID {
		return graph, nil
	}

	snapDir := worldlineSnapshotsDir(inst)
	rawTargetSnap := strings.TrimSpace(graph.Nodes[targetIdx].SnapshotFile)
	if rawTargetSnap == "" {
		return models.WorldlineGraph{}, fmt.Errorf("secili dunya cizgisinin snapshot arsivi henuz olusturulmamis")
	}
	targetSnap := filepath.Base(rawTargetSnap)
	if targetSnap == "" || targetSnap == "." || targetSnap == ".." {
		return models.WorldlineGraph{}, fmt.Errorf("secili dunya cizgisinin snapshot arsivi henuz olusturulmamis")
	}
	targetSnapPath := filepath.Join(snapDir, targetSnap)
	if _, err := os.Stat(targetSnapPath); err != nil {
		return models.WorldlineGraph{}, fmt.Errorf("snapshot dosyasi bulunamadi: %s", targetSnap)
	}

	now := time.Now().UTC()
	if autoSaveCurrent && activeIdx >= 0 {
		activeNode := &graph.Nodes[activeIdx]
		activeWorld := firstNonEmptyWorldName(activeNode.WorldName, resolveActiveWorldName(inst))
		rawActiveSnap := strings.TrimSpace(activeNode.SnapshotFile)
		activeSnap := ""
		if rawActiveSnap != "" {
			activeSnap = filepath.Base(rawActiveSnap)
		}
		if activeSnap == "" || activeSnap == "." || activeSnap == ".." {
			activeSnap = activeNode.ID + ".zip"
		}
		activeSnapPath := filepath.Join(snapDir, activeSnap)
		if err := zipWorldSnapshot(inst, activeWorld, activeSnapPath); err != nil {
			return models.WorldlineGraph{}, err
		}
		activeNode.SnapshotFile = activeSnap
		activeNode.WorldName = activeWorld
		if info, sErr := os.Stat(activeSnapPath); sErr == nil {
			activeNode.SizeBytes = info.Size()
		}
		activeNode.UpdatedAt = now
		if activeNode.ThumbnailSource != "custom" {
			if tf, ts, ok := captureWorldThumbnail(inst, activeNode.ID, activeWorld); ok {
				if activeNode.ThumbnailFile != "" && activeNode.ThumbnailFile != tf {
					removeThumbnailIfExists(inst, activeNode.ThumbnailFile)
				}
				activeNode.ThumbnailFile = tf
				activeNode.ThumbnailSource = ts
				activeNode.HasThumbnail = true
			}
		}
	}

	targetNode := &graph.Nodes[targetIdx]
	targetWorld := firstNonEmptyWorldName(targetNode.WorldName, resolveActiveWorldName(inst))
	if err := restoreWorldSnapshot(inst, targetWorld, targetSnapPath); err != nil {
		return models.WorldlineGraph{}, err
	}

	if props, pErr := engine.ReadProperties(inst.Path); pErr == nil {
		if strings.TrimSpace(props["level-name"]) != targetWorld {
			props["level-name"] = targetWorld
			_ = engine.WriteProperties(inst.Path, props)
		}
	}

	graph.ActiveNodeID = targetNode.ID
	graph.UpdatedAt = now
	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, err
	}
	return graph, nil
}

// UpdateWorldlineNode updates editable properties (name, note, divergence, accentColor, parentId) on a node.
func UpdateWorldlineNode(inst models.ServerInstance, nodeID string, patch WorldlineNodePatch) (models.WorldlineGraph, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}

	idx := -1
	byID := make(map[string]models.WorldlineNode, len(graph.Nodes))
	for i, n := range graph.Nodes {
		byID[n.ID] = n
		if n.ID == nodeID {
			idx = i
		}
	}
	if idx < 0 {
		return models.WorldlineGraph{}, fmt.Errorf("dunya cizgisi bulunamadi: %s", nodeID)
	}

	if patch.ParentID != nil {
		newParent := strings.TrimSpace(*patch.ParentID)
		if newParent == nodeID {
			return models.WorldlineGraph{}, fmt.Errorf("bir dugum kendisinin ustu olamaz")
		}
		if newParent != "" {
			if _, ok := byID[newParent]; !ok {
				return models.WorldlineGraph{}, fmt.Errorf("ust dunya cizgisi bulunamadi: %s", newParent)
			}
			// Walk ancestors of newParent to ensure no cycle back to nodeID
			cur := newParent
			visited := map[string]bool{}
			for cur != "" && !visited[cur] {
				if cur == nodeID {
					return models.WorldlineGraph{}, fmt.Errorf("dongusel baglanti olusturulamaz")
				}
				visited[cur] = true
				cur = byID[cur].ParentID
			}
		}
		graph.Nodes[idx].ParentID = newParent
	}

	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		graph.Nodes[idx].Name = strings.TrimSpace(*patch.Name)
	}
	if patch.Note != nil {
		graph.Nodes[idx].Note = strings.TrimSpace(*patch.Note)
	}
	if patch.Divergence != nil && strings.TrimSpace(*patch.Divergence) != "" {
		graph.Nodes[idx].Divergence = strings.TrimSpace(*patch.Divergence)
	}
	if patch.AccentColor != nil {
		graph.Nodes[idx].AccentColor = normalizeAccentColor(*patch.AccentColor, idx)
	}

	now := time.Now().UTC()
	graph.Nodes[idx].UpdatedAt = now
	graph.UpdatedAt = now
	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, err
	}
	return graph, nil
}

// UpdateWorldlineLayout batch-updates (x, y) graph positions for Worldline nodes.
func UpdateWorldlineLayout(inst models.ServerInstance, points []models.WorldlineLayoutPoint) (models.WorldlineGraph, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}

	posMap := make(map[string]models.WorldlineLayoutPoint, len(points))
	for _, pt := range points {
		if pt.ID == "" || math.IsNaN(pt.X) || math.IsInf(pt.X, 0) || math.IsNaN(pt.Y) || math.IsInf(pt.Y, 0) {
			continue
		}
		posMap[pt.ID] = pt
	}

	now := time.Now().UTC()
	changed := false
	for i := range graph.Nodes {
		if pt, ok := posMap[graph.Nodes[i].ID]; ok {
			graph.Nodes[i].X = pt.X
			graph.Nodes[i].Y = pt.Y
			graph.Nodes[i].UpdatedAt = now
			changed = true
		}
	}
	if changed {
		graph.UpdatedAt = now
		if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
			return models.WorldlineGraph{}, err
		}
	}
	return graph, nil
}

// DeleteWorldlineNode deletes a non-active Worldline node, reparenting its children cleanly.
func DeleteWorldlineNode(inst models.ServerInstance, nodeID string) (models.WorldlineGraph, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}
	if len(graph.Nodes) <= 1 {
		return models.WorldlineGraph{}, fmt.Errorf("son dunya cizgisi silinemez")
	}
	if nodeID == graph.ActiveNodeID {
		return models.WorldlineGraph{}, fmt.Errorf("aktif dunya cizgisi silinemez, once baska bir cizgiye gecin")
	}

	idx := -1
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == nodeID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return models.WorldlineGraph{}, fmt.Errorf("dunya cizgisi bulunamadi: %s", nodeID)
	}

	deleted := graph.Nodes[idx]
	nextNodes := make([]models.WorldlineNode, 0, len(graph.Nodes)-1)
	for i, n := range graph.Nodes {
		if i == idx {
			continue
		}
		if n.ParentID == deleted.ID {
			n.ParentID = deleted.ParentID
		}
		nextNodes = append(nextNodes, n)
	}
	graph.Nodes = nextNodes
	graph.UpdatedAt = time.Now().UTC()

	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, err
	}
	if deleted.SnapshotFile != "" {
		_ = os.Remove(filepath.Join(worldlineSnapshotsDir(inst), filepath.Base(deleted.SnapshotFile)))
	}
	if deleted.ThumbnailFile != "" {
		removeThumbnailIfExists(inst, deleted.ThumbnailFile)
	}
	return graph, nil
}

func scaleImageMaxWidth(src image.Image, maxW int) image.Image {
	b := src.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 || w <= maxW {
		return src
	}
	newW := maxW
	newH := int(math.Round(float64(h) * float64(newW) / float64(w)))
	if newH < 1 {
		newH = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	for y := 0; y < newH; y++ {
		sy := b.Min.Y + (y*h)/newH
		for x := 0; x < newW; x++ {
			sx := b.Min.X + (x*w)/newW
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// SaveWorldlineCustomThumbnail decodes, downscales if large, and stores a custom PNG preview for nodeID.
func SaveWorldlineCustomThumbnail(inst models.ServerInstance, nodeID string, rawBytes []byte) (models.WorldlineGraph, error) {
	if len(rawBytes) == 0 {
		return models.WorldlineGraph{}, fmt.Errorf("bos gorsel dosyasi")
	}
	if len(rawBytes) > maxWorldlineThumbBytes {
		return models.WorldlineGraph{}, fmt.Errorf("gorsel boyutu 8 MB sinirini asiyor")
	}
	decoded, _, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return models.WorldlineGraph{}, fmt.Errorf("gecerli bir PNG/JPEG gorseli degil: %w", err)
	}
	scaled := scaleImageMaxWidth(decoded, maxWorldlineThumbWidth)

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, scaled); err != nil {
		return models.WorldlineGraph{}, err
	}

	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}
	idx := -1
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == nodeID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return models.WorldlineGraph{}, fmt.Errorf("dunya cizgisi bulunamadi: %s", nodeID)
	}

	if err := os.MkdirAll(worldlineThumbsDir(inst), 0o755); err != nil {
		return models.WorldlineGraph{}, err
	}
	thumbName := nodeID + ".png"
	if prev := graph.Nodes[idx].ThumbnailFile; prev != "" && prev != thumbName {
		removeThumbnailIfExists(inst, prev)
	}
	if err := os.WriteFile(filepath.Join(worldlineThumbsDir(inst), thumbName), pngBuf.Bytes(), 0o644); err != nil {
		return models.WorldlineGraph{}, err
	}

	now := time.Now().UTC()
	graph.Nodes[idx].HasThumbnail = true
	graph.Nodes[idx].ThumbnailSource = "custom"
	graph.Nodes[idx].ThumbnailFile = thumbName
	graph.Nodes[idx].UpdatedAt = now
	graph.UpdatedAt = now
	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, err
	}
	return graph, nil
}

// RefreshWorldlineThumbnail recaptures the world or server icon onto nodeID from disk.
func RefreshWorldlineThumbnail(inst models.ServerInstance, nodeID string) (models.WorldlineGraph, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return models.WorldlineGraph{}, err
	}
	idx := -1
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == nodeID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return models.WorldlineGraph{}, fmt.Errorf("dunya cizgisi bulunamadi: %s", nodeID)
	}

	worldName := firstNonEmptyWorldName(graph.Nodes[idx].WorldName, resolveActiveWorldName(inst))
	tf, ts, ok := captureWorldThumbnail(inst, nodeID, worldName)
	if !ok {
		return models.WorldlineGraph{}, fmt.Errorf("dunya klasoru henuz olusmamis — sunucuyu en az bir kez baslatin veya ozel gorsel yukleyin")
	}
	if prev := graph.Nodes[idx].ThumbnailFile; prev != "" && prev != tf {
		removeThumbnailIfExists(inst, prev)
	}
	now := time.Now().UTC()
	graph.Nodes[idx].HasThumbnail = true
	graph.Nodes[idx].ThumbnailSource = ts
	graph.Nodes[idx].ThumbnailFile = tf
	graph.Nodes[idx].UpdatedAt = now
	graph.UpdatedAt = now
	if err := writeWorldlineGraphAtomic(inst, graph); err != nil {
		return models.WorldlineGraph{}, err
	}
	return graph, nil
}

// SyncActiveWorldlineAfterStop updates size, cumulative playtime, and auto-captures the latest world map/icon
// thumbnail on the active Worldline node whenever the Minecraft server stops.
func SyncActiveWorldlineAfterStop(inst models.ServerInstance, sessionSeconds int64) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return
	}

	activeIdx := -1
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == graph.ActiveNodeID {
			activeIdx = i
			break
		}
	}
	if activeIdx < 0 {
		return
	}

	active := &graph.Nodes[activeIdx]
	worldName := firstNonEmptyWorldName(active.WorldName, resolveActiveWorldName(inst))
	active.WorldName = worldName
	if size := worldTotalSizeBytes(inst, worldName); size > 0 {
		active.SizeBytes = size
	}
	if sessionSeconds > 0 {
		active.PlaySeconds += sessionSeconds
	}

	if active.ThumbnailSource != "custom" {
		if tf, ts, ok := captureWorldThumbnail(inst, active.ID, worldName); ok {
			if active.ThumbnailFile != "" && active.ThumbnailFile != tf {
				removeThumbnailIfExists(inst, active.ThumbnailFile)
			}
			active.ThumbnailFile = tf
			active.ThumbnailSource = ts
			active.HasThumbnail = true
		}
	}

	now := time.Now().UTC()
	active.UpdatedAt = now
	graph.UpdatedAt = now
	_ = writeWorldlineGraphAtomic(inst, graph)
}

// WorldlineThumbnailPath returns the filesystem path and MIME type of nodeID's preview thumbnail.
func WorldlineThumbnailPath(inst models.ServerInstance, nodeID string) (string, string, error) {
	mu := getWorldlineMutex(inst.Path)
	mu.Lock()
	defer mu.Unlock()

	graph, err := ensureWorldlineGraphLocked(inst)
	if err != nil {
		return "", "", err
	}
	for _, n := range graph.Nodes {
		if n.ID == nodeID {
			if !n.HasThumbnail || n.ThumbnailFile == "" {
				return "", "", os.ErrNotExist
			}
			full := filepath.Join(worldlineThumbsDir(inst), filepath.Base(n.ThumbnailFile))
			if _, sErr := os.Stat(full); sErr != nil {
				return "", "", sErr
			}
			ext := strings.ToLower(filepath.Ext(full))
			mime := "image/png"
			if ext == ".jpg" || ext == ".jpeg" {
				mime = "image/jpeg"
			}
			return full, mime, nil
		}
	}
	return "", "", os.ErrNotExist
}

// SortedWorldlineNodes returns a deterministic slice of nodes ordered by creation time then ID.
func SortedWorldlineNodes(nodes []models.WorldlineNode) []models.WorldlineNode {
	out := make([]models.WorldlineNode, len(nodes))
	copy(out, nodes)
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func firstNonEmptyWorldName(values ...string) string {
	for _, v := range values {
		if s := sanitizeWorldName(v); s != "" {
			return s
		}
	}
	return "world"
}
