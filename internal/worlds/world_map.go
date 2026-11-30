package worlds

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	nbtTagEnd       = 0
	nbtTagByte      = 1
	nbtTagShort     = 2
	nbtTagInt       = 3
	nbtTagLong      = 4
	nbtTagFloat     = 5
	nbtTagDouble    = 6
	nbtTagByteArray = 7
	nbtTagString    = 8
	nbtTagList      = 9
	nbtTagCompound  = 10
	nbtTagIntArray  = 11
	nbtTagLongArray = 12
)

type nbtCursor struct {
	data []byte
	pos  int
}

func (c *nbtCursor) rem() int {
	return len(c.data) - c.pos
}

func (c *nbtCursor) readByte() (byte, bool) {
	if c.rem() < 1 {
		return 0, false
	}
	b := c.data[c.pos]
	c.pos++
	return b, true
}

func (c *nbtCursor) readU16() (uint16, bool) {
	if c.rem() < 2 {
		return 0, false
	}
	v := binary.BigEndian.Uint16(c.data[c.pos:])
	c.pos += 2
	return v, true
}

func (c *nbtCursor) readI32() (int32, bool) {
	if c.rem() < 4 {
		return 0, false
	}
	v := int32(binary.BigEndian.Uint32(c.data[c.pos:]))
	c.pos += 4
	return v, true
}

func (c *nbtCursor) readI64() (int64, bool) {
	if c.rem() < 8 {
		return 0, false
	}
	v := int64(binary.BigEndian.Uint64(c.data[c.pos:]))
	c.pos += 8
	return v, true
}

func (c *nbtCursor) skip(n int) bool {
	if n < 0 || c.rem() < n {
		return false
	}
	c.pos += n
	return true
}

func (c *nbtCursor) readString() (string, bool) {
	l, ok := c.readU16()
	if !ok || c.rem() < int(l) {
		return "", false
	}
	s := string(c.data[c.pos : c.pos+int(l)])
	c.pos += int(l)
	return s, true
}

type chunkSurfaceData struct {
	hasYPos     bool
	yPos        int32
	heightLongs []int64
	motionLongs []int64
	sections    []sectionBiomeInfo
	hasSurface  bool
}

type sectionBiomeInfo struct {
	y       int8
	palette []string
}

func skipNBTValue(c *nbtCursor, tagType byte, depth int) bool {
	if depth > 32 {
		return false
	}
	switch tagType {
	case nbtTagEnd:
		return true
	case nbtTagByte:
		return c.skip(1)
	case nbtTagShort:
		return c.skip(2)
	case nbtTagInt, nbtTagFloat:
		return c.skip(4)
	case nbtTagLong, nbtTagDouble:
		return c.skip(8)
	case nbtTagByteArray:
		n, ok := c.readI32()
		if !ok || n < 0 {
			return false
		}
		return c.skip(int(n))
	case nbtTagString:
		_, ok := c.readString()
		return ok
	case nbtTagIntArray:
		n, ok := c.readI32()
		if !ok || n < 0 || n > 1<<20 {
			return false
		}
		return c.skip(int(n) * 4)
	case nbtTagLongArray:
		n, ok := c.readI32()
		if !ok || n < 0 || n > 1<<20 {
			return false
		}
		return c.skip(int(n) * 8)
	case nbtTagList:
		elemType, ok := c.readByte()
		if !ok {
			return false
		}
		n, ok := c.readI32()
		if !ok || n < 0 || n > 1<<20 {
			return false
		}
		for i := int32(0); i < n; i++ {
			if !skipNBTValue(c, elemType, depth+1) {
				return false
			}
		}
		return true
	case nbtTagCompound:
		for {
			t, ok := c.readByte()
			if !ok {
				return false
			}
			if t == nbtTagEnd {
				return true
			}
			if _, ok := c.readString(); !ok {
				return false
			}
			if !skipNBTValue(c, t, depth+1) {
				return false
			}
		}
	default:
		return false
	}
}

func readNBTLongArray(c *nbtCursor) ([]int64, bool) {
	n, ok := c.readI32()
	if !ok || n < 0 || n > 4096 || c.rem() < int(n)*8 {
		return nil, false
	}
	out := make([]int64, n)
	for i := int32(0); i < n; i++ {
		v, ok := c.readI64()
		if !ok {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

func readNBTIntArray(c *nbtCursor) ([]int32, bool) {
	n, ok := c.readI32()
	if !ok || n < 0 || n > 4096 || c.rem() < int(n)*4 {
		return nil, false
	}
	out := make([]int32, n)
	for i := int32(0); i < n; i++ {
		v, ok := c.readI32()
		if !ok {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

type spawnCoords struct {
	x, z int
	ok   bool
}

func parseLevelDatSpawn(raw []byte) (int, int, bool) {
	gr, err := gzip.NewReader(bytes.NewReader(raw))
	var unzipped []byte
	if err == nil {
		unzipped, err = io.ReadAll(io.LimitReader(gr, 8<<20))
		_ = gr.Close()
		if err != nil {
			return 0, 0, false
		}
	} else {
		unzipped = raw
	}

	c := &nbtCursor{data: unzipped}
	rootType, ok := c.readByte()
	if !ok || rootType != nbtTagCompound {
		return 0, 0, false
	}
	if _, ok := c.readString(); !ok {
		return 0, 0, false
	}

	var spawn spawnCoords
	var walk func(path string, depth int) bool
	walk = func(path string, depth int) bool {
		if depth > 16 {
			return false
		}
		for {
			t, ok := c.readByte()
			if !ok {
				return false
			}
			if t == nbtTagEnd {
				return true
			}
			name, ok := c.readString()
			if !ok {
				return false
			}
			full := name
			if path != "" {
				full = path + "." + name
			}
			switch {
			case t == nbtTagCompound && (full == "Data" || full == "Data.spawn"):
				if !walk(full, depth+1) {
					return false
				}
			case t == nbtTagInt && full == "Data.SpawnX":
				v, ok := c.readI32()
				if !ok {
					return false
				}
				spawn.x = int(v)
				spawn.ok = true
			case t == nbtTagInt && full == "Data.SpawnZ":
				v, ok := c.readI32()
				if !ok {
					return false
				}
				spawn.z = int(v)
				spawn.ok = true
			case t == nbtTagIntArray && full == "Data.spawn.pos":
				arr, ok := readNBTIntArray(c)
				if !ok {
					return false
				}
				if len(arr) >= 3 {
					spawn.x = int(arr[0])
					spawn.z = int(arr[2])
					spawn.ok = true
				}
			default:
				if !skipNBTValue(c, t, depth+1) {
					return false
				}
			}
		}
	}
	walk("", 0)
	return spawn.x, spawn.z, spawn.ok
}

func parseChunkSurfaceNBT(raw []byte) chunkSurfaceData {
	var out chunkSurfaceData
	c := &nbtCursor{data: raw}
	rootType, ok := c.readByte()
	if !ok || rootType != nbtTagCompound {
		return out
	}
	if _, ok := c.readString(); !ok {
		return out
	}

	parseHeightmaps := func(depth int) bool {
		for {
			t, ok := c.readByte()
			if !ok {
				return false
			}
			if t == nbtTagEnd {
				return true
			}
			name, ok := c.readString()
			if !ok {
				return false
			}
			if t == nbtTagLongArray && name == "WORLD_SURFACE" {
				if arr, ok := readNBTLongArray(c); ok {
					out.heightLongs = arr
				} else {
					return false
				}
			} else if t == nbtTagLongArray && name == "MOTION_BLOCKING" {
				if arr, ok := readNBTLongArray(c); ok {
					out.motionLongs = arr
				} else {
					return false
				}
			} else if !skipNBTValue(c, t, depth+1) {
				return false
			}
		}
	}

	parseBiomesCompound := func(depth int) ([]string, bool) {
		var palette []string
		for {
			t, ok := c.readByte()
			if !ok {
				return nil, false
			}
			if t == nbtTagEnd {
				return palette, true
			}
			name, ok := c.readString()
			if !ok {
				return nil, false
			}
			if t == nbtTagList && name == "palette" {
				elemType, ok := c.readByte()
				if !ok {
					return nil, false
				}
				count, ok := c.readI32()
				if !ok || count < 0 || count > 256 {
					return nil, false
				}
				for i := int32(0); i < count; i++ {
					if elemType == nbtTagString {
						s, ok := c.readString()
						if !ok {
							return nil, false
						}
						palette = append(palette, s)
					} else if !skipNBTValue(c, elemType, depth+1) {
						return nil, false
					}
				}
			} else if !skipNBTValue(c, t, depth+1) {
				return nil, false
			}
		}
	}

	parseSectionCompound := func(depth int) bool {
		var sec sectionBiomeInfo
		hasY := false
		for {
			t, ok := c.readByte()
			if !ok {
				return false
			}
			if t == nbtTagEnd {
				if hasY && len(sec.palette) > 0 {
					out.sections = append(out.sections, sec)
				}
				return true
			}
			name, ok := c.readString()
			if !ok {
				return false
			}
			if t == nbtTagByte && name == "Y" {
				b, ok := c.readByte()
				if !ok {
					return false
				}
				sec.y = int8(b)
				hasY = true
			} else if t == nbtTagCompound && name == "biomes" {
				pal, ok := parseBiomesCompound(depth + 1)
				if !ok {
					return false
				}
				sec.palette = pal
			} else if !skipNBTValue(c, t, depth+1) {
				return false
			}
		}
	}

	parseRootOrLevel := func(isRoot bool, depth int) bool {
		for {
			t, ok := c.readByte()
			if !ok {
				return false
			}
			if t == nbtTagEnd {
				return true
			}
			name, ok := c.readString()
			if !ok {
				return false
			}
			switch {
			case (t == nbtTagInt || t == nbtTagByte || t == nbtTagShort) && name == "yPos":
				var v int32
				var okY bool
				switch t {
				case nbtTagInt:
					v, okY = c.readI32()
				case nbtTagShort:
					var sv uint16
					sv, okY = c.readU16()
					v = int32(int16(sv))
				case nbtTagByte:
					var bv byte
					bv, okY = c.readByte()
					v = int32(int8(bv))
				}
				if !okY {
					return false
				}
				out.yPos = v
				out.hasYPos = true
			case t == nbtTagCompound && name == "Heightmaps":
				if !parseHeightmaps(depth + 1) {
					return false
				}
			case t == nbtTagCompound && isRoot && name == "Level":
				if !func() bool {
					for {
						lt, ok := c.readByte()
						if !ok {
							return false
						}
						if lt == nbtTagEnd {
							return true
						}
						lname, ok := c.readString()
						if !ok {
							return false
						}
						if lt == nbtTagCompound && lname == "Heightmaps" {
							if !parseHeightmaps(depth + 2) {
								return false
							}
						} else if lt == nbtTagList && (lname == "Sections" || lname == "sections") {
							elemType, ok := c.readByte()
							if !ok {
								return false
							}
							count, ok := c.readI32()
							if !ok || count < 0 || count > 64 {
								return false
							}
							for i := int32(0); i < count; i++ {
								if elemType == nbtTagCompound {
									if !parseSectionCompound(depth + 2) {
										return false
									}
								} else if !skipNBTValue(c, elemType, depth+2) {
									return false
								}
							}
						} else if !skipNBTValue(c, lt, depth+2) {
							return false
						}
					}
				}() {
					return false
				}
			case t == nbtTagList && (name == "sections" || name == "Sections"):
				elemType, ok := c.readByte()
				if !ok {
					return false
				}
				count, ok := c.readI32()
				if !ok || count < 0 || count > 64 {
					return false
				}
				for i := int32(0); i < count; i++ {
					if elemType == nbtTagCompound {
						if !parseSectionCompound(depth + 1) {
							return false
						}
					} else if !skipNBTValue(c, elemType, depth+1) {
						return false
					}
				}
			default:
				if !skipNBTValue(c, t, depth+1) {
					return false
				}
			}
		}
	}

	parseRootOrLevel(true, 0)
	if len(out.heightLongs) > 0 || len(out.motionLongs) > 0 {
		out.hasSurface = true
	}
	return out
}

func unpackChunkHeightmap(longs []int64, minY int) [256]int {
	var heights [256]int
	if len(longs) == 0 {
		return heights
	}

	bits := 9
	if len(longs) != 37 && len(longs) != 36 {
		for _, candidate := range []int{9, 10, 8, 11, 12} {
			perLong := 64 / candidate
			expectedNonStraddle := (256 + perLong - 1) / perLong
			if len(longs) == expectedNonStraddle {
				bits = candidate
				break
			}
			expectedStraddle := (256*candidate + 63) / 64
			if len(longs) == expectedStraddle {
				bits = candidate
				break
			}
		}
	}
	mask := uint64((1 << bits) - 1)
	perLong := 64 / bits
	expectedNonStraddle := (256 + perLong - 1) / perLong

	if len(longs) >= expectedNonStraddle {
		// Minecraft 1.16+ non-straddling compact long array
		for i := 0; i < 256; i++ {
			li := i / perLong
			bo := (i % perLong) * bits
			val := int((uint64(longs[li]) >> bo) & mask)
			heights[i] = minY + val
		}
		return heights
	}

	// Minecraft 1.13–1.15 straddling long array
	for i := 0; i < 256; i++ {
		bitIdx := i * bits
		li := bitIdx / 64
		bo := bitIdx % 64
		if li >= len(longs) {
			break
		}
		v := uint64(longs[li]) >> bo
		if bo+bits > 64 && li+1 < len(longs) {
			v |= uint64(longs[li+1]) << (64 - bo)
		}
		heights[i] = minY + int(v&mask)
	}
	return heights
}

func readChunkFromRegionFile(regionPath string, localX, localZ int) (chunkSurfaceData, bool) {
	f, err := os.Open(regionPath)
	if err != nil {
		return chunkSurfaceData{}, false
	}
	defer f.Close()

	idx := (localX & 31) + (localZ&31)*32
	var loc [4]byte
	if _, err := f.ReadAt(loc[:], int64(idx*4)); err != nil {
		return chunkSurfaceData{}, false
	}
	sectorOffset := int64(loc[0])<<16 | int64(loc[1])<<8 | int64(loc[2])
	sectorCount := int64(loc[3])
	if sectorOffset < 2 || sectorCount <= 0 {
		return chunkSurfaceData{}, false
	}

	var hdr [5]byte
	chunkStart := sectorOffset * 4096
	if _, err := f.ReadAt(hdr[:], chunkStart); err != nil {
		return chunkSurfaceData{}, false
	}
	dataLen := int64(binary.BigEndian.Uint32(hdr[:4]))
	if dataLen <= 1 || dataLen > sectorCount*4096 {
		return chunkSurfaceData{}, false
	}
	compType := hdr[4]
	compressed := make([]byte, dataLen-1)
	if _, err := f.ReadAt(compressed, chunkStart+5); err != nil {
		return chunkSurfaceData{}, false
	}

	var nbtRaw []byte
	switch compType {
	case 1: // gzip
		gr, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return chunkSurfaceData{}, false
		}
		nbtRaw, err = io.ReadAll(io.LimitReader(gr, 8<<20))
		_ = gr.Close()
		if err != nil {
			return chunkSurfaceData{}, false
		}
	case 2: // zlib (standard Anvil)
		zr, err := zlib.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return chunkSurfaceData{}, false
		}
		nbtRaw, err = io.ReadAll(io.LimitReader(zr, 8<<20))
		_ = zr.Close()
		if err != nil {
			return chunkSurfaceData{}, false
		}
	case 3: // uncompressed
		nbtRaw = compressed
	default:
		return chunkSurfaceData{}, false
	}

	cs := parseChunkSurfaceNBT(nbtRaw)
	if !cs.hasSurface {
		return chunkSurfaceData{}, false
	}
	return cs, true
}

func firstPopulatedChunkInRegions(regionDir string) (cx, cz int, ok bool) {
	entries, err := os.ReadDir(regionDir)
	if err != nil {
		return 0, 0, false
	}
	type mcaFile struct {
		path string
		rx   int
		rz   int
		mod  int64
	}
	var mcas []mcaFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".mca") {
			continue
		}
		parts := strings.Split(strings.TrimSuffix(e.Name(), ".mca"), ".")
		if len(parts) != 3 || parts[0] != "r" {
			continue
		}
		rx, errX := strconv.Atoi(parts[1])
		rz, errZ := strconv.Atoi(parts[2])
		if errX != nil || errZ != nil {
			continue
		}
		var mod int64
		if info, sErr := e.Info(); sErr == nil {
			mod = info.ModTime().UnixNano()
		}
		mcas = append(mcas, mcaFile{
			path: filepath.Join(regionDir, e.Name()),
			rx:   rx,
			rz:   rz,
			mod:  mod,
		})
	}
	sort.Slice(mcas, func(i, j int) bool {
		return mcas[i].mod > mcas[j].mod
	})
	if len(mcas) > 8 {
		mcas = mcas[:8]
	}

	var locs [4096]byte
	for _, rf := range mcas {
		f, err := os.Open(rf.path)
		if err != nil {
			continue
		}
		n, rErr := f.ReadAt(locs[:], 0)
		_ = f.Close()
		if rErr != nil && n < 4096 {
			continue
		}
		for i := 0; i < 1024; i++ {
			off := i * 4
			if locs[off] != 0 || locs[off+1] != 0 || locs[off+2] != 0 {
				lx := i & 31
				lz := i >> 5
				return rf.rx*32 + lx, rf.rz*32 + lz, true
			}
		}
	}
	return 0, 0, false
}

func biomeBaseColor(biome string, y int) color.RGBA {
	b := strings.ToLower(strings.TrimPrefix(biome, "minecraft:"))
	switch {
	case strings.Contains(b, "deep_ocean") || strings.Contains(b, "deep_lukewarm") || strings.Contains(b, "deep_cold"):
		return color.RGBA{24, 62, 138, 255}
	case strings.Contains(b, "frozen_ocean"):
		return color.RGBA{130, 178, 224, 255}
	case strings.Contains(b, "warm_ocean") || strings.Contains(b, "lukewarm_ocean"):
		return color.RGBA{34, 139, 198, 255}
	case strings.Contains(b, "ocean"):
		return color.RGBA{30, 88, 176, 255}
	case strings.Contains(b, "river"):
		return color.RGBA{45, 118, 205, 255}
	case strings.Contains(b, "cherry"):
		return color.RGBA{236, 138, 186, 255}
	case strings.Contains(b, "pale_garden"):
		return color.RGBA{128, 136, 146, 255}
	case strings.Contains(b, "mushroom"):
		return color.RGBA{148, 114, 152, 255}
	case strings.Contains(b, "badlands") || strings.Contains(b, "mesa"):
		return color.RGBA{196, 108, 62, 255}
	case strings.Contains(b, "desert"):
		return color.RGBA{222, 202, 134, 255}
	case strings.Contains(b, "beach") || strings.Contains(b, "stony_shore"):
		if y <= 63 {
			return color.RGBA{214, 198, 132, 255}
		}
		return color.RGBA{188, 174, 118, 255}
	case strings.Contains(b, "snow") || strings.Contains(b, "ice") || strings.Contains(b, "frozen_peaks") || strings.Contains(b, "jagged_peaks") || strings.Contains(b, "grove"):
		return color.RGBA{226, 234, 244, 255}
	case strings.Contains(b, "bamboo") || strings.Contains(b, "jungle"):
		return color.RGBA{46, 166, 72, 255}
	case strings.Contains(b, "mangrove") || strings.Contains(b, "swamp"):
		if y <= 63 {
			return color.RGBA{56, 102, 92, 255}
		}
		return color.RGBA{76, 118, 72, 255}
	case strings.Contains(b, "dark_forest"):
		return color.RGBA{48, 92, 44, 255}
	case strings.Contains(b, "birch"):
		return color.RGBA{106, 156, 74, 255}
	case strings.Contains(b, "taiga") || strings.Contains(b, "spruce"):
		return color.RGBA{58, 112, 78, 255}
	case strings.Contains(b, "savanna"):
		return color.RGBA{162, 166, 76, 255}
	case strings.Contains(b, "forest"):
		return color.RGBA{64, 136, 68, 255}
	case strings.Contains(b, "stony_peaks") || strings.Contains(b, "windswept") || strings.Contains(b, "hills"):
		if y > 96 {
			return color.RGBA{148, 156, 166, 255}
		}
		return color.RGBA{96, 146, 86, 255}
	default:
		if y <= 62 {
			return color.RGBA{40, 106, 184, 255}
		}
		if y > 120 {
			return color.RGBA{182, 192, 204, 255}
		}
		return color.RGBA{88, 162, 78, 255}
	}
}

func pickSurfaceBiome(sections []sectionBiomeInfo, surfaceY int) string {
	if len(sections) == 0 {
		return "minecraft:plains"
	}
	targetSecY := surfaceY >> 4
	bestIdx := 0
	bestDist := 1000
	for i, s := range sections {
		if len(s.palette) == 0 {
			continue
		}
		d := int(s.y) - targetSecY
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	pal := sections[bestIdx].palette
	if len(pal) == 0 {
		return "minecraft:plains"
	}
	for _, name := range pal {
		if !strings.Contains(name, "cave") && !strings.Contains(name, "deep_dark") {
			return name
		}
	}
	return pal[0]
}

// RenderJavaWorldMapPNG renders a 288x160 top-down shaded terrain map around spawn (or first populated chunks)
// from a Java Edition world's Anvil region/*.mca files.
func RenderJavaWorldMapPNG(worldDir string) ([]byte, bool) {
	regionDir := filepath.Join(worldDir, "region")
	if _, err := os.Stat(regionDir); err != nil {
		return nil, false
	}

	spawnX, spawnZ, hasSpawn := 0, 0, false
	if rawLevel, err := os.ReadFile(filepath.Join(worldDir, "level.dat")); err == nil {
		spawnX, spawnZ, hasSpawn = parseLevelDatSpawn(rawLevel)
	}

	centerCX := spawnX >> 4
	centerCZ := spawnZ >> 4

	const (
		chunksW = 9 // 144 blocks
		chunksH = 5 // 80 blocks
		gridW   = chunksW * 16
		gridH   = chunksH * 16
	)

	loadGrid := func(cX, cZ int) (heights []int, biomes []string, valid []bool, populated int) {
		heights = make([]int, gridW*gridH)
		biomes = make([]string, gridW*gridH)
		valid = make([]bool, gridW*gridH)
		startCX := cX - chunksW/2
		startCZ := cZ - chunksH/2

		for dz := 0; dz < chunksH; dz++ {
			for dx := 0; dx < chunksW; dx++ {
				cx := startCX + dx
				cz := startCZ + dz
				rx := floorDiv(cx, 32)
				rz := floorDiv(cz, 32)
				lx := cx - rx*32
				lz := cz - rz*32
				mcaPath := filepath.Join(regionDir, fmt.Sprintf("r.%d.%d.mca", rx, rz))
				cs, ok := readChunkFromRegionFile(mcaPath, lx, lz)
				if !ok {
					continue
				}
				minY := 0
				if cs.hasYPos {
					minY = int(cs.yPos) * 16
				} else if len(cs.heightLongs) == 37 {
					// Pre-2836 chunk heights default minY=0 unless negative yPos present
					minY = 0
				}
				longs := cs.heightLongs
				if len(longs) == 0 {
					longs = cs.motionLongs
				}
				hArr := unpackChunkHeightmap(longs, minY)
				populated++
				for bz := 0; bz < 16; bz++ {
					for bx := 0; bx < 16; bx++ {
						gx := dx*16 + bx
						gz := dz*16 + bz
						pos := gz*gridW + gx
						y := hArr[bz*16+bx]
						heights[pos] = y
						biomes[pos] = pickSurfaceBiome(cs.sections, y)
						valid[pos] = true
					}
				}
			}
		}
		return heights, biomes, valid, populated
	}

	heights, biomes, valid, populated := loadGrid(centerCX, centerCZ)
	if populated == 0 {
		if fcX, fcZ, ok := firstPopulatedChunkInRegions(regionDir); ok {
			centerCX, centerCZ = fcX, fcZ
			hasSpawn = false
			heights, biomes, valid, populated = loadGrid(centerCX, centerCZ)
		}
	}
	if populated == 0 {
		return nil, false
	}

	const scale = 2
	imgW := gridW * scale // 288
	imgH := gridH * scale // 160
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))

	for gz := 0; gz < gridH; gz++ {
		for gx := 0; gx < gridW; gx++ {
			pos := gz*gridW + gx
			var c color.RGBA
			if !valid[pos] {
				if ((gx>>3)+(gz>>3))%2 == 0 {
					c = color.RGBA{11, 17, 32, 255}
				} else {
					c = color.RGBA{15, 23, 42, 255}
				}
			} else {
				y := heights[pos]
				c = biomeBaseColor(biomes[pos], y)

				// Northwest directional terrain hill-shading
				shade := 0
				if gx > 0 && valid[pos-1] {
					diffX := y - heights[pos-1]
					if diffX > 0 {
						shade += 16
					} else if diffX < 0 {
						shade -= 16
					}
				}
				if gz > 0 && valid[pos-gridW] {
					diffZ := y - heights[pos-gridW]
					if diffZ > 0 {
						shade += 18
					} else if diffZ < 0 {
						shade -= 18
					}
				}
				if y > 72 {
					shade += int(math.Min(22, float64(y-72)/3))
				}
				c.R = clampByte(int(c.R) + shade)
				c.G = clampByte(int(c.G) + shade)
				c.B = clampByte(int(c.B) + shade)
			}

			for sy := 0; sy < scale; sy++ {
				for sx := 0; sx < scale; sx++ {
					img.SetRGBA(gx*scale+sx, gz*scale+sy, c)
				}
			}
		}
	}

	// Draw spawn crosshair if in viewport
	if hasSpawn {
		startBX := (centerCX - chunksW/2) * 16
		startBZ := (centerCZ - chunksH/2) * 16
		px := (spawnX - startBX) * scale
		pz := (spawnZ - startBZ) * scale
		if px >= 6 && px < imgW-6 && pz >= 6 && pz < imgH-6 {
			marker := color.RGBA{251, 191, 36, 255}
			ring := color.RGBA{15, 23, 42, 255}
			for d := -5; d <= 5; d++ {
				img.SetRGBA(px+d, pz, marker)
				img.SetRGBA(px, pz+d, marker)
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					if dx*dx+dy*dy <= 4 {
						img.SetRGBA(px+dx, pz+dy, ring)
					}
				}
			}
			img.SetRGBA(px, pz, marker)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

// RenderFallbackWorldPreviewPNG draws a deterministic biome-themed terrain map preview when raw .mca chunks
// or native world_icon.jpeg snapshots are not yet present on disk.
func RenderFallbackWorldPreviewPNG(worldName, biomeHint string) ([]byte, error) {
	const w, h = 288, 160
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	hint := strings.ToLower(biomeHint)
	if hint == "" {
		hint = "plains"
	}
	hf := fnv.New32a()
	_, _ = hf.Write([]byte(worldName + "|" + hint))
	seed := float64(hf.Sum32()%997) + 13.0

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			bx := x / 3
			bz := y / 3
			n := math.Sin((float64(bx)+seed)*0.19)*math.Cos((float64(bz)+seed*0.7)*0.21)*12 +
				math.Sin(float64(bx+bz)*0.09)*6
			elev := 68 + int(math.Round(n))
			c := biomeBaseColor(hint, elev)

			nLeft := math.Sin((float64(bx-1)+seed)*0.19)*math.Cos((float64(bz)+seed*0.7)*0.21)*12 +
				math.Sin(float64(bx-1+bz)*0.09)*6
			shade := 0
			if n > nLeft {
				shade = 12
			} else if n < nLeft {
				shade = -12
			}
			c.R = clampByte(int(c.R) + shade)
			c.G = clampByte(int(c.G) + shade)
			c.B = clampByte(int(c.B) + shade)
			img.SetRGBA(x, y, c)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func floorDiv(a, b int) int {
	q := a / b
	r := a % b
	if r != 0 && ((r < 0) != (b < 0)) {
		q--
	}
	return q
}

func clampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
