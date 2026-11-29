package addons

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchOnlineSkinsTrendingAndSearchWithDedup(t *testing.T) {
	hashPlayer := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashOther := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hashMojang := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

	slimPayload := fmt.Sprintf(`{"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/%s","metadata":{"model":"slim"}}}}`, hashPlayer)
	slimVal := base64.StdEncoding.EncodeToString([]byte(slimPayload))

	classicPayload := fmt.Sprintf(`{"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/%s"}}}`, hashMojang)
	classicVal := base64.StdEncoding.EncodeToString([]byte(classicPayload))

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/crafty/trending":
			var items []string
			for i := 0; i < 10; i++ {
				h := fmt.Sprintf("%064x", i+1)
				items = append(items, fmt.Sprintf(`{"id":"c-%d","hash":%q,"slim":%v,"players_count":%d,"views_lifetime":%d,"first_player":{"username":"Trend%d"}}`,
					i, h, i%2 == 1, 100-i, 500-i, i))
			}
			_, _ = fmt.Fprintf(w, `{"success":true,"data":[%s]}`, strings.Join(items, ","))

		case r.URL.Path == "/crafty/search":
			q := strings.ToLower(r.URL.Query().Get("search"))
			if q == "kurisu" {
				_, _ = fmt.Fprintf(w, `{"success":true,"data":[{"id":"dup-id","hash":%q,"slim":false,"players_count":5},{"id":"other-id","hash":%q,"slim":false,"players_count":42,"first_player":{"username":"Mayuri"}}]}`,
					strings.ToUpper(hashPlayer), hashOther)
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"data":[]}`))

		case r.URL.Path == "/playerdb/Kurisu":
			_, _ = fmt.Fprintf(w, `{"success":true,"data":{"player":{"id":"p-kurisu","username":"Kurisu","skin_texture":"https://textures.minecraft.net/texture/%s","properties":[{"name":"textures","value":%q}]}}}`,
				hashPlayer, slimVal)

		case r.URL.Path == "/playerdb/FallbackUser":
			http.NotFound(w, r)

		case r.URL.Path == "/mojang/profile/FallbackUser":
			_, _ = w.Write([]byte(`{"id":"069a79f444e94726a5befca90e38aaf5","name":"FallbackUser"}`))

		case r.URL.Path == "/mojang/session/069a79f444e94726a5befca90e38aaf5":
			_, _ = fmt.Fprintf(w, `{"id":"069a79f444e94726a5befca90e38aaf5","name":"FallbackUser","properties":[{"name":"textures","value":%q}]}`, classicVal)

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	prevTrend, prevSearch := craftyTrendingURL, craftySearchURL
	prevPDB, prevMojP, prevMojS := playerDBURL, mojangProfileURL, mojangSessionURL
	craftyTrendingURL = mockSrv.URL + "/crafty/trending"
	craftySearchURL = mockSrv.URL + "/crafty/search"
	playerDBURL = mockSrv.URL + "/playerdb"
	mojangProfileURL = mockSrv.URL + "/mojang/profile"
	mojangSessionURL = mockSrv.URL + "/mojang/session"
	t.Cleanup(func() {
		craftyTrendingURL, craftySearchURL = prevTrend, prevSearch
		playerDBURL, mojangProfileURL, mojangSessionURL = prevPDB, prevMojP, prevMojS
	})

	ctx := context.Background()

	// 1. Trending default showcase
	trRes, err := SearchOnlineSkins(ctx, "", 1)
	if err != nil {
		t.Fatalf("trending SearchOnlineSkins failed: %v", err)
	}
	if len(trRes.Skins) != 10 || !trRes.HasMore {
		t.Fatalf("expected 10 trending skins + HasMore=true, got len=%d hasMore=%v", len(trRes.Skins), trRes.HasMore)
	}
	if trRes.Skins[0].PreviewURL != "https://visage.surgeplay.com/full/192/"+trRes.Skins[0].TextureHash {
		t.Fatalf("unexpected preview URL: %q", trRes.Skins[0].PreviewURL)
	}

	// 2. Player lookup + Crafty search deduplication
	srRes, err := SearchOnlineSkins(ctx, "Kurisu", 1)
	if err != nil {
		t.Fatalf("search Kurisu failed: %v", err)
	}
	if len(srRes.Skins) != 2 {
		t.Fatalf("expected 2 deduplicated skins, got %d: %+v", len(srRes.Skins), srRes.Skins)
	}
	if srRes.Skins[0].Source != "player" || srRes.Skins[0].Name != "Kurisu" || srRes.Skins[0].Variant != "slim" {
		t.Fatalf("expected exact slim player skin first, got %+v", srRes.Skins[0])
	}
	if srRes.Skins[1].TextureHash != hashOther || srRes.Skins[1].Source != "crafty" {
		t.Fatalf("expected distinct crafty skin second, got %+v", srRes.Skins[1])
	}

	// 3. PlayerDB -> Mojang session fallback
	fbRes, err := SearchOnlineSkins(ctx, "FallbackUser", 1)
	if err != nil {
		t.Fatalf("fallback search failed: %v", err)
	}
	if len(fbRes.Skins) != 1 || fbRes.Skins[0].TextureHash != hashMojang || fbRes.Skins[0].Variant != "classic" {
		t.Fatalf("unexpected Mojang fallback result: %+v", fbRes.Skins)
	}
}

func TestDownloadMojangTexturePNGValidationAndFetch(t *testing.T) {
	pngBytes := makeTestPNG(t, 64, 64, color.NRGBA{R: 50, G: 180, B: 220, A: 255})
	validHash := "7efdaf465b2d8df1a5cd5a582948e838abf34c379221c4494a7605e3918115b6"

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/"+validHash {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer mockSrv.Close()

	prevBase := mojangTextureBaseURL
	mojangTextureBaseURL = mockSrv.URL
	t.Cleanup(func() { mojangTextureBaseURL = prevBase })

	for _, bad := range []string{"", "../etc/passwd", "https://evil.example/skin.png", "not-hex-hash"} {
		if _, err := DownloadMojangTexturePNG(context.Background(), bad); err == nil {
			t.Fatalf("expected error for invalid texture hash %q", bad)
		}
	}

	got, err := DownloadMojangTexturePNG(context.Background(), validHash)
	if err != nil {
		t.Fatalf("DownloadMojangTexturePNG failed: %v", err)
	}
	if !bytes.Equal(got, pngBytes) {
		t.Fatalf("downloaded PNG bytes do not match source (%d vs %d)", len(got), len(pngBytes))
	}
}
