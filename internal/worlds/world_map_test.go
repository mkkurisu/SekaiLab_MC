package worlds

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

func appendNBTString(buf *bytes.Buffer, s string) {
	var lbuf [2]byte
	binary.BigEndian.PutUint16(lbuf[:], uint16(len(s)))
	buf.Write(lbuf[:])
	buf.WriteString(s)
}

func appendNBTTagHeader(buf *bytes.Buffer, tagType byte, name string) {
	buf.WriteByte(tagType)
	appendNBTString(buf, name)
}

func buildSyntheticLevelDat(spawnX, spawnZ int32) []byte {
	var raw bytes.Buffer
	appendNBTTagHeader(&raw, nbtTagCompound, "")
	appendNBTTagHeader(&raw, nbtTagCompound, "Data")
	appendNBTTagHeader(&raw, nbtTagInt, "SpawnX")
	_ = binary.Write(&raw, binary.BigEndian, spawnX)
	appendNBTTagHeader(&raw, nbtTagInt, "SpawnZ")
	_ = binary.Write(&raw, binary.BigEndian, spawnZ)
	raw.WriteByte(nbtTagEnd)
	raw.WriteByte(nbtTagEnd)

	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write(raw.Bytes())
	_ = gz.Close()
	return gzBuf.Bytes()
}

func packNonStraddle9BitHeightmap(yOffset int) []int64 {
	// 256 entries, 7 entries per uint64 => 37 longs (Minecraft 1.16+ compact heightmap format)
	out := make([]int64, 37)
	for i := 0; i < 256; i++ {
		li := i / 7
		bo := (i % 7) * 9
		val := uint64(yOffset + ((i + (i / 16)) % 14))
		out[li] |= int64((val & 0x1FF) << bo)
	}
	return out
}

func buildSyntheticChunkNBT(yPos int32, heightValOffset int, biomeName string) []byte {
	var raw bytes.Buffer
	appendNBTTagHeader(&raw, nbtTagCompound, "")

	appendNBTTagHeader(&raw, nbtTagInt, "yPos")
	_ = binary.Write(&raw, binary.BigEndian, yPos)

	appendNBTTagHeader(&raw, nbtTagCompound, "Heightmaps")
	hmLongs := packNonStraddle9BitHeightmap(heightValOffset)
	appendNBTTagHeader(&raw, nbtTagLongArray, "WORLD_SURFACE")
	_ = binary.Write(&raw, binary.BigEndian, int32(len(hmLongs)))
	for _, lv := range hmLongs {
		_ = binary.Write(&raw, binary.BigEndian, lv)
	}
	raw.WriteByte(nbtTagEnd)

	// sections list (1 section at Y=4 containing cherry_grove biome palette)
	appendNBTTagHeader(&raw, nbtTagList, "sections")
	raw.WriteByte(nbtTagCompound)
	_ = binary.Write(&raw, binary.BigEndian, int32(1))

	appendNBTTagHeader(&raw, nbtTagByte, "Y")
	raw.WriteByte(byte(4))
	appendNBTTagHeader(&raw, nbtTagCompound, "biomes")
	appendNBTTagHeader(&raw, nbtTagList, "palette")
	raw.WriteByte(nbtTagString)
	_ = binary.Write(&raw, binary.BigEndian, int32(1))
	appendNBTString(&raw, biomeName)
	raw.WriteByte(nbtTagEnd) // end biomes
	raw.WriteByte(nbtTagEnd) // end section

	raw.WriteByte(nbtTagEnd) // end root

	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(raw.Bytes())
	_ = zw.Close()
	return zbuf.Bytes()
}

func writeSyntheticRegionFile(t *testing.T, mcaPath string, localX, localZ int, zlibChunk []byte) {
	t.Helper()
	// 2 header sectors (8192 bytes) + chunk sectors starting at sector 2
	totalPayload := 5 + len(zlibChunk)
	sectors := (totalPayload + 4095) / 4096
	buf := make([]byte, (2+sectors)*4096)

	idx := (localX & 31) + (localZ&31)*32
	buf[idx*4] = 0
	buf[idx*4+1] = 0
	buf[idx*4+2] = 2 // sector offset = 2
	buf[idx*4+3] = byte(sectors)

	chunkOff := 2 * 4096
	binary.BigEndian.PutUint32(buf[chunkOff:], uint32(1+len(zlibChunk)))
	buf[chunkOff+4] = 2 // zlib compression
	copy(buf[chunkOff+5:], zlibChunk)

	if err := os.WriteFile(mcaPath, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRenderJavaWorldMapPNGAndRefreshWorldlineThumbnail(t *testing.T) {
	srvDir := t.TempDir()
	worldDir := filepath.Join(srvDir, "world")
	regionDir := filepath.Join(worldDir, "region")
	if err := os.MkdirAll(regionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worldDir, "level.dat"), buildSyntheticLevelDat(8, 8), 0o644); err != nil {
		t.Fatal(err)
	}
	// Y = -64 + 132 = 68 (above sea level), Cherry Grove biome
	chunk := buildSyntheticChunkNBT(-4, 132, "minecraft:cherry_grove")
	writeSyntheticRegionFile(t, filepath.Join(regionDir, "r.0.0.mca"), 0, 0, chunk)

	pngBytes, ok := RenderJavaWorldMapPNG(worldDir)
	if !ok || len(pngBytes) == 0 {
		t.Fatalf("expected RenderJavaWorldMapPNG to succeed on synthetic Anvil chunk")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("decode map png config failed: %v", err)
	}
	if cfg.Width != 288 || cfg.Height != 160 {
		t.Fatalf("expected 288x160 world map image, got %dx%d", cfg.Width, cfg.Height)
	}

	inst := models.ServerInstance{
		ID:          "paper-map",
		Engine:      models.EnginePaper,
		Path:        srvDir,
		ActiveWorld: "world",
	}
	graph, err := RefreshWorldlineThumbnail(inst, worldlineRootID)
	if err != nil {
		t.Fatalf("RefreshWorldlineThumbnail failed without world_icon.png: %v", err)
	}
	root := graph.Nodes[0]
	if !root.HasThumbnail || root.ThumbnailSource != "world_map" {
		t.Fatalf("expected thumbnailSource=world_map, got hasThumb=%v source=%q", root.HasThumbnail, root.ThumbnailSource)
	}
}

func TestSyncActiveWorldlineAfterStopPreservesCustomThumb(t *testing.T) {
	srvDir := t.TempDir()
	worldDir := filepath.Join(srvDir, "world")
	regionDir := filepath.Join(worldDir, "region")
	_ = os.MkdirAll(regionDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "level.dat"), buildSyntheticLevelDat(0, 0), 0o644)

	inst := models.ServerInstance{
		ID:          "paper-stop",
		Engine:      models.EnginePaper,
		Path:        srvDir,
		ActiveWorld: "world",
	}

	g0, err := LoadWorldlineGraph(inst)
	if err != nil {
		t.Fatal(err)
	}
	if len(g0.Nodes) != 1 {
		t.Fatalf("expected 1 root node")
	}

	// Simulate first stop after playing 125 seconds with no custom thumbnail -> captures world_map fallback
	SyncActiveWorldlineAfterStop(inst, 125)
	g1, err := LoadWorldlineGraph(inst)
	if err != nil {
		t.Fatal(err)
	}
	if g1.Nodes[0].PlaySeconds != 125 || !g1.Nodes[0].HasThumbnail || g1.Nodes[0].ThumbnailSource != "world_map" {
		t.Fatalf("expected playSeconds=125 & world_map thumb after stop, got %+v", g1.Nodes[0])
	}

	// Upload custom thumbnail -> subsequent SyncActiveWorldlineAfterStop must NOT overwrite custom image
	customPNG := makeTestPNG(t, 64, 36, color.RGBA{236, 72, 153, 255})
	if _, err := SaveWorldlineCustomThumbnail(inst, worldlineRootID, customPNG); err != nil {
		t.Fatal(err)
	}
	SyncActiveWorldlineAfterStop(inst, 75)
	g2, err := LoadWorldlineGraph(inst)
	if err != nil {
		t.Fatal(err)
	}
	if g2.Nodes[0].PlaySeconds != 200 || g2.Nodes[0].ThumbnailSource != "custom" {
		t.Fatalf("expected accumulated playSeconds=200 & preserved custom thumb, got %+v", g2.Nodes[0])
	}
}
