package addons

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNormalizeMinecraftSkinPNG(t *testing.T) {
	p64 := makeTestPNG(t, 64, 64, color.NRGBA{R: 120, G: 40, B: 200, A: 255})
	out64, resized, err := NormalizeMinecraftSkinPNG(p64)
	if err != nil || resized || !bytes.Equal(out64, p64) {
		t.Fatalf("expected 64x64 pass-through, got resized=%v err=%v", resized, err)
	}

	p128 := makeTestPNG(t, 128, 128, color.NRGBA{R: 15, G: 210, B: 90, A: 180})
	out128, resized128, err := NormalizeMinecraftSkinPNG(p128)
	if err != nil || !resized128 {
		t.Fatalf("expected 128x128 resize to 64x64, got resized=%v err=%v", resized128, err)
	}
	decoded, err := png.Decode(bytes.NewReader(out128))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Bounds().Dx() != 64 || decoded.Bounds().Dy() != 64 {
		t.Fatalf("expected resized 64x64, got %dx%d", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}

	pBad := makeTestPNG(t, 50, 70, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	if _, _, err := NormalizeMinecraftSkinPNG(pBad); err == nil {
		t.Fatal("expected invalid skin dimensions error for 50x70")
	}
}

func TestMineSkinUploadAndSkinsRestorerCustomSkinLifecycle(t *testing.T) {
	texJSON := `{"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/abc123def","metadata":{"model":"slim"}}}}`
	texVal := base64.StdEncoding.EncodeToString([]byte(texJSON))

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.FormValue("variant") != "slim" {
			t.Fatalf("expected variant=slim, got %q", r.FormValue("variant"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"success":true,"skin":{"variant":"slim","texture":{"data":{"value":%q,"signature":"sig-xyz"},"url":{"skin":"https://textures.minecraft.net/texture/abc123def"}}}}`, texVal)
	}))
	defer mockSrv.Close()

	prevURL := mineSkinGenerateURL
	mineSkinGenerateURL = mockSrv.URL
	t.Cleanup(func() { mineSkinGenerateURL = prevURL })

	pngBytes := makeTestPNG(t, 64, 64, color.NRGBA{R: 255, G: 100, B: 50, A: 255})
	val, sig, texURL, variant, err := UploadPNGToMineSkin(context.Background(), pngBytes, "slim")
	if err != nil {
		t.Fatalf("UploadPNGToMineSkin failed: %v", err)
	}
	if val != texVal || sig != "sig-xyz" || variant != "slim" || !strings.Contains(texURL, "abc123def") {
		t.Fatalf("unexpected upload response: val=%q sig=%q variant=%q url=%q", val, sig, variant, texURL)
	}

	srvDir := t.TempDir()
	paperInst := models.ServerInstance{ID: "p1", Engine: models.EnginePaper, Path: srvDir}
	saved, err := SaveSkinsRestorerCustomSkin(paperInst, "My Tensura.png", val, sig)
	if err != nil {
		t.Fatalf("SaveSkinsRestorerCustomSkin failed: %v", err)
	}
	if saved.Name != "my_tensura" || saved.Variant != "slim" {
		t.Fatalf("unexpected saved skin info: %+v", saved)
	}
	if !strings.HasPrefix(saved.TextureURL, "https://textures.minecraft.net/texture/") {
		t.Fatalf("expected https texture URL, got %q", saved.TextureURL)
	}

	list := ListCustomSkins(paperInst)
	if len(list) != 1 || list[0].Name != "my_tensura" {
		t.Fatalf("unexpected ListCustomSkins result: %+v", list)
	}

	if err := DeleteCustomSkin(paperInst, "my_tensura"); err != nil {
		t.Fatalf("DeleteCustomSkin failed: %v", err)
	}
	if after := ListCustomSkins(paperInst); len(after) != 0 {
		t.Fatalf("expected 0 skins after delete, got %+v", after)
	}
}

func TestResolveTargetPlayerNameAndKnownPlayers(t *testing.T) {
	srvDir := t.TempDir()
	paperInst := models.ServerInstance{ID: "p1", Engine: models.EnginePaper, Path: srvDir}
	_ = os.MkdirAll(filepath.Join(srvDir, "plugins"), 0o755)
	_ = os.WriteFile(filepath.Join(srvDir, "plugins", "SkinsRestorer.jar"), []byte("jar"), 0o644)
	if !HasSkinsRestorerPlugin(paperInst) {
		t.Fatal("expected HasSkinsRestorerPlugin true for Paper")
	}

	_ = os.WriteFile(filepath.Join(srvDir, "usercache.json"), []byte(`[{"name":".Yuuta0203","uuid":"00000000-0000-0000-0009-01f1dba11519"},{"name":"kurisu","uuid":"65df11b0-d009-348c-a422-fb02e5a81d47"}]`), 0o644)
	known := ListKnownPlayerNames(paperInst, []models.PlayerInfo{{Name: "ActivePlayer"}})
	if len(known) != 3 {
		t.Fatalf("expected 3 known players, got %v", known)
	}
	if got := ResolveTargetPlayerName("yuuta0203", known); got != ".Yuuta0203" {
		t.Fatalf("expected prefix resolution to .Yuuta0203, got %q", got)
	}
	if got := ResolveTargetPlayerName("bad;cmd\nop", known); got != "" {
		t.Fatalf("expected command injection input rejected, got %q", got)
	}
}

func TestSkinAssignmentsAndFabricAndBedrockPacks(t *testing.T) {
	// 1. OfflinePlayerUUID determinism & assignment persistence across Paper and Fabric
	u1 := OfflinePlayerUUID("Steve")
	u2 := OfflinePlayerUUID("Steve")
	if u1 == "" || u1 != u2 || len(u1) != 36 {
		t.Fatalf("expected deterministic 36-char UUIDv3, got %q / %q", u1, u2)
	}

	fabricDir := t.TempDir()
	fabricInst := models.ServerInstance{ID: "f1", Engine: models.EngineFabric, Path: fabricDir}
	_ = os.MkdirAll(filepath.Join(fabricDir, "mods"), 0o755)
	_ = os.WriteFile(filepath.Join(fabricDir, "mods", "SkinsRestorer-Mod-Fabric-15.12.6.jar"), []byte("jar"), 0o644)
	if !HasSkinsRestorerPlugin(fabricInst) {
		t.Fatal("expected HasSkinsRestorerPlugin true for Fabric mods/")
	}
	if _, err := SaveSkinsRestorerCustomSkin(fabricInst, "gojo", "val", "sig"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fabricDir, "config", "skinsrestorer", "skins", "gojo.customskin")); err != nil {
		t.Fatalf("expected .customskin in config/skinsrestorer/skins/: %v", err)
	}
	if err := SavePlayerSkinAssignment(fabricInst, "Kurisu", "gojo"); err != nil {
		t.Fatalf("SavePlayerSkinAssignment failed: %v", err)
	}
	if !PlayerSkinFileMatches(fabricInst, "Kurisu", "gojo") {
		t.Fatal("expected PlayerSkinFileMatches true for persisted offline Java assignment")
	}
	if err := ClearPlayerSkinAssignment(fabricInst, "Kurisu"); err != nil {
		t.Fatal(err)
	}
	if PlayerSkinFileMatches(fabricInst, "Kurisu", "gojo") {
		t.Fatal("expected PlayerSkinFileMatches false after ClearPlayerSkinAssignment")
	}

	// 2. Bedrock PNG Skin Pack Studio preserves 128x128 HD PNG and exports valid .mcpack
	bdsDir := t.TempDir()
	bdsInst := models.ServerInstance{ID: "bds1", Name: "Bedrock Hub", Engine: models.EngineBDS, Path: bdsDir}
	hdPNG := makeTestPNG(t, 128, 128, color.NRGBA{R: 50, G: 180, B: 240, A: 255})
	savedBDS, err := SaveBedrockSkinPNG(bdsInst, "Tensura HD.png", "slim", hdPNG)
	if err != nil {
		t.Fatalf("SaveBedrockSkinPNG failed: %v", err)
	}
	if savedBDS.Width != 128 || savedBDS.Height != 128 || savedBDS.Variant != "slim" {
		t.Fatalf("expected 128x128 slim preserved, got %+v", savedBDS)
	}
	bdsList := ListBedrockSkins(bdsInst)
	if len(bdsList) != 1 || bdsList[0].Name != "tensura_hd" {
		t.Fatalf("unexpected ListBedrockSkins: %+v", bdsList)
	}

	packPath := filepath.Join(t.TempDir(), "tensura.mcpack")
	if err := ExportBedrockSkinPack(bdsInst, "", packPath); err != nil {
		t.Fatalf("ExportBedrockSkinPack failed: %v", err)
	}
	zr, err := zip.OpenReader(packPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	found := map[string]bool{}
	for _, f := range zr.File {
		found[f.Name] = true
	}
	for _, req := range []string{"manifest.json", "skins.json", "texts/en_US.lang", "texts/tr_TR.lang", "tensura_hd.png"} {
		if !found[req] {
			t.Fatalf("expected %q inside .mcpack archive, found=%v", req, found)
		}
	}

	if err := DeleteBedrockSkin(bdsInst, "tensura_hd"); err != nil {
		t.Fatal(err)
	}
	if after := ListBedrockSkins(bdsInst); len(after) != 0 {
		t.Fatalf("expected empty bedrock skins after delete, got %+v", after)
	}
}
