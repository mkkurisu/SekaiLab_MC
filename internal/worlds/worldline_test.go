package worlds

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

func makeTestPNG(t *testing.T, w, h int, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fill)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode failed: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int, fill color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fill)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg encode failed: %v", err)
	}
	return buf.Bytes()
}

func TestLoadWorldlineGraphBootstrapsRootAndBedrockIcon(t *testing.T) {
	rootDir := t.TempDir()
	worldDir := filepath.Join(rootDir, "worlds", "Bedrock level")
	if err := os.MkdirAll(worldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worldDir, "levelname.txt"), []byte("Bedrock level"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worldDir, "world_icon.jpeg"), makeTestJPEG(t, 64, 36, color.RGBA{16, 185, 129, 255}), 0o644); err != nil {
		t.Fatal(err)
	}

	inst := models.ServerInstance{
		ID:          "bds-1",
		Engine:      models.EngineBDS,
		Path:        rootDir,
		ActiveWorld: "Bedrock level",
	}

	graph, err := LoadWorldlineGraph(inst)
	if err != nil {
		t.Fatalf("LoadWorldlineGraph failed: %v", err)
	}
	if graph.ActiveNodeID != worldlineRootID {
		t.Fatalf("expected active node %q, got %q", worldlineRootID, graph.ActiveNodeID)
	}
	if len(graph.Nodes) != 1 {
		t.Fatalf("expected 1 bootstrapped root node, got %d", len(graph.Nodes))
	}
	root := graph.Nodes[0]
	if root.Divergence != "1.048596" {
		t.Fatalf("expected divergence 1.048596, got %q", root.Divergence)
	}
	if !root.HasThumbnail || root.ThumbnailSource != "world_icon" {
		t.Fatalf("expected bedrock world_icon thumbnail capture, got hasThumb=%v source=%q", root.HasThumbnail, root.ThumbnailSource)
	}
	thumbPath, mime, err := WorldlineThumbnailPath(inst, root.ID)
	if err != nil || mime != "image/jpeg" {
		t.Fatalf("WorldlineThumbnailPath failed: err=%v mime=%q path=%q", err, mime, thumbPath)
	}
}

func TestWorldlineBranchSwitchNetherEndAndHistoricalBranch(t *testing.T) {
	rootDir := t.TempDir()
	overworld := filepath.Join(rootDir, "world")
	nether := filepath.Join(rootDir, "world_nether")
	endDir := filepath.Join(rootDir, "world_the_end")
	for _, d := range []string{overworld, nether, endDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(overworld, "level.dat"), []byte("root-overworld"), 0o644)
	_ = os.WriteFile(filepath.Join(nether, "nether.dat"), []byte("root-nether"), 0o644)
	_ = os.WriteFile(filepath.Join(endDir, "end.dat"), []byte("root-end"), 0o644)

	inst := models.ServerInstance{
		ID:          "paper-1",
		Engine:      models.EnginePaper,
		Path:        rootDir,
		ActiveWorld: "world",
	}

	if _, err := LoadWorldlineGraph(inst); err != nil {
		t.Fatalf("LoadWorldlineGraph failed: %v", err)
	}

	// Branch A from live active root (auto-snapshots root too!)
	graph, branchA, err := CreateWorldlineBranch(inst, CreateWorldlineOpts{
		Name:        "Pre-Dragon Test",
		Note:        "Before fighting Ender Dragon",
		AccentColor: "violet",
	})
	if err != nil {
		t.Fatalf("CreateWorldlineBranch A failed: %v", err)
	}
	if graph.ActiveNodeID != branchA.ID {
		t.Fatalf("expected new branch %q active, got %q", branchA.ID, graph.ActiveNodeID)
	}
	if branchA.X == 0 || branchA.Y == 0 {
		t.Fatalf("expected auto layout position, got (%v,%v)", branchA.X, branchA.Y)
	}
	if graph.Nodes[0].SnapshotFile == "" {
		t.Fatalf("expected root baseline snapshot to be created automatically")
	}

	// Mutate live world inside Branch A (and remove Nether to simulate dimension divergence)
	_ = os.WriteFile(filepath.Join(overworld, "level.dat"), []byte("branchA-modified"), 0o644)
	_ = os.WriteFile(filepath.Join(endDir, "dragon-slain.txt"), []byte("dead"), 0o644)

	// Rewind to root (autoSaveCurrent = true should save Branch A edits!)
	graph, err = SwitchWorldline(inst, worldlineRootID, true)
	if err != nil {
		t.Fatalf("SwitchWorldline to root failed: %v", err)
	}
	if graph.ActiveNodeID != worldlineRootID {
		t.Fatalf("expected root active, got %q", graph.ActiveNodeID)
	}
	rawOver, _ := os.ReadFile(filepath.Join(overworld, "level.dat"))
	if string(rawOver) != "root-overworld" {
		t.Fatalf("expected restored root overworld, got %q", string(rawOver))
	}
	if _, err := os.Stat(filepath.Join(endDir, "dragon-slain.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected branchA file dragon-slain.txt to vanish when rewound to root")
	}

	// Switch forward back to Branch A and verify Branch A edits survived!
	graph, err = SwitchWorldline(inst, branchA.ID, true)
	if err != nil {
		t.Fatalf("SwitchWorldline to branchA failed: %v", err)
	}
	rawBranchA, _ := os.ReadFile(filepath.Join(overworld, "level.dat"))
	if string(rawBranchA) != "branchA-modified" {
		t.Fatalf("expected branchA edits preserved, got %q", string(rawBranchA))
	}
	if _, err := os.Stat(filepath.Join(endDir, "dragon-slain.txt")); err != nil {
		t.Fatalf("expected branchA dragon-slain.txt preserved: %v", err)
	}

	// Create historical branch B directly from non-active parent (root)
	graph, branchB, err := CreateWorldlineBranch(inst, CreateWorldlineOpts{
		ParentID: worldlineRootID,
		Name:     "Peaceful Build",
	})
	if err != nil {
		t.Fatalf("CreateWorldlineBranch B from root failed: %v", err)
	}
	if graph.ActiveNodeID != branchA.ID {
		t.Fatalf("historical branch should not change active node %q, got %q", branchA.ID, graph.ActiveNodeID)
	}

	// Switch to Branch B -> must have root's state, not Branch A's
	if _, err := SwitchWorldline(inst, branchB.ID, true); err != nil {
		t.Fatalf("SwitchWorldline to branchB failed: %v", err)
	}
	rawBranchB, _ := os.ReadFile(filepath.Join(overworld, "level.dat"))
	if string(rawBranchB) != "root-overworld" {
		t.Fatalf("expected branchB cloned from root state, got %q", string(rawBranchB))
	}
}

func TestWorldlineLayoutCustomThumbAndDeleteReparent(t *testing.T) {
	rootDir := t.TempDir()
	overworld := filepath.Join(rootDir, "world")
	_ = os.MkdirAll(overworld, 0o755)
	_ = os.WriteFile(filepath.Join(overworld, "level.dat"), []byte("alpha"), 0o644)

	inst := models.ServerInstance{
		ID:          "paper-2",
		Engine:      models.EnginePaper,
		Path:        rootDir,
		ActiveWorld: "world",
	}

	if _, err := LoadWorldlineGraph(inst); err != nil {
		t.Fatal(err)
	}
	_, child1, err := CreateWorldlineBranch(inst, CreateWorldlineOpts{Name: "Beta"})
	if err != nil {
		t.Fatal(err)
	}
	_, child2, err := CreateWorldlineBranch(inst, CreateWorldlineOpts{ParentID: child1.ID, Name: "Gamma"})
	if err != nil {
		t.Fatal(err)
	}

	// Layout batch update
	graph, err := UpdateWorldlineLayout(inst, []models.WorldlineLayoutPoint{
		{ID: child1.ID, X: 420, Y: 310},
		{ID: child2.ID, X: 740, Y: 410},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotC1 models.WorldlineNode
	for _, n := range graph.Nodes {
		if n.ID == child1.ID {
			gotC1 = n
		}
	}
	if gotC1.X != 420 || gotC1.Y != 310 {
		t.Fatalf("expected updated layout (420,310), got (%v,%v)", gotC1.X, gotC1.Y)
	}

	// Upload oversized custom PNG thumbnail (> 640px wide) and verify scaled output
	largePNG := makeTestPNG(t, 1280, 720, color.RGBA{139, 92, 246, 255})
	graph, err = SaveWorldlineCustomThumbnail(inst, child1.ID, largePNG)
	if err != nil {
		t.Fatalf("SaveWorldlineCustomThumbnail failed: %v", err)
	}
	thumbPath, mime, err := WorldlineThumbnailPath(inst, child1.ID)
	if err != nil || mime != "image/png" {
		t.Fatalf("thumbnail path failed: %v (%s)", err, mime)
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != maxWorldlineThumbWidth || cfg.Height != 360 {
		t.Fatalf("expected scaled thumbnail 640x360, got %dx%d", cfg.Width, cfg.Height)
	}

	// Cannot delete active node
	if _, err := DeleteWorldlineNode(inst, child2.ID); err == nil {
		t.Fatalf("expected error deleting active node")
	}

	// Deleting middle node child1 should reparent child2 to wl-root
	graph, err = DeleteWorldlineNode(inst, child1.ID)
	if err != nil {
		t.Fatalf("DeleteWorldlineNode failed: %v", err)
	}
	for _, n := range graph.Nodes {
		if n.ID == child2.ID && n.ParentID != worldlineRootID {
			t.Fatalf("expected child2 reparented to %q, got %q", worldlineRootID, n.ParentID)
		}
	}
}
