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
	"sync/atomic"
	"testing"
)

func TestSearchOnlineSkinsMultiSiteFilteringAndDedup(t *testing.T) {
	hashPlayer := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashMineSkinGirl := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hashMineSkinOther := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	hashMojang := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

	slimPayload := fmt.Sprintf(`{"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/%s","metadata":{"model":"slim"}}}}`, hashPlayer)
	slimVal := base64.StdEncoding.EncodeToString([]byte(slimPayload))

	classicPayload := fmt.Sprintf(`{"textures":{"SKIN":{"url":"http://textures.minecraft.net/texture/%s"}}}`, hashMojang)
	classicVal := base64.StdEncoding.EncodeToString([]byte(classicPayload))

	skinMCUUID1 := "11111111-1111-1111-1111-111111111111"
	skinMCUUID2 := "22222222-2222-2222-2222-222222222222"

	var playerLookupCallsForGirl atomic.Int32

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/skinmc/skins/tagged/girl" || r.URL.Path == "/skinmc/skins":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<a href="https://skinmc.net/skins/%s" class="card"></a><a href="https://skinmc.net/skins/%s" class="card"></a>`, skinMCUUID1, skinMCUUID2)

		case r.URL.Path == "/ncs/gallery/skins":
			w.Header().Set("Content-Type", "text/html")
			q := r.URL.Query().Get("search")
			if q == "girl" {
				_, _ = w.Write([]byte(`<a class="abs" aria-label="Rose Girl" href="/skins/101/~rose-girl"></a><a class="abs" aria-label="Sakura" href="/skins/102/~sakura"></a>`))
				return
			}
			_, _ = w.Write([]byte(`<a class="abs" aria-label="Trending Shoe" href="/skins/103/~trending"></a>`))

		case r.URL.Path == "/mcskins/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<div class="skin"><a class="skin-img" href="/skin/minbitt"><img width="80" height="150" src="/assets/images/p/skin-minbitt-preview-mid.png" alt="Minbitt" /></a></div>`))

		case r.URL.Path == "/mcskins/search":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<a href="/skin/hoodiegirl" class="searchprev"><img src="/assets/images/p/skin-hoodiegirl-preview-small.png" alt="Hoodie Girl" /></a>`))

		case r.URL.Path == "/mskins/en/skins":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<a class="skin_link" href="https://mskins.net/en/skin/qCritz-A1b2C"><img src="/render/full/350/qCritz.png" alt="Minecraft skin qCritz"></a><a class="skin_link" href="https://mskins.net/en/skin/Girl-3XP2x"><img src="/uploads/preview3d/63/5c/Girl_350.png" alt="Minecraft skin Cute Girl"></a>`))

		case r.URL.Path == "/mskins/en/search":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<a class="skin_link" href="https://mskins.net/en/skin/Girl-3XP2x"><img src="/uploads/preview3d/63/5c/Girl_350.png" alt="Minecraft skin Cute Girl"></a>`))

		case r.URL.Path == "/mineskin/skins":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"skins":[{"uuid":"ms1","name":"kawaii_girl","texture":%q},{"uuid":"ms2","name":"unrelated_knight","texture":%q},{"uuid":"ms3","name":null,"texture":%q}]}`,
				hashMineSkinGirl, hashMineSkinOther, hashMineSkinOther)

		case r.URL.Path == "/crafty/trending":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"data":[{"id":"c-1","hash":%q,"slim":false,"players_count":250,"first_player":{"username":"TopCrafty"}}]}`, hashMojang)

		case r.URL.Path == "/crafty/search":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"data":[{"id":"c-2","hash":%q,"slim":false,"players_count":42,"first_player":{"username":"PlayerOne"}}]}`, hashMineSkinOther)

		case r.URL.Path == "/playerdb/girl":
			playerLookupCallsForGirl.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"data":{"player":{"id":"p-steve","username":"girl","properties":[{"name":"textures","value":%q}]}}}`, classicVal)

		case r.URL.Path == "/playerdb/Kurisu":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"data":{"player":{"id":"p-kurisu","username":"Kurisu","properties":[{"name":"textures","value":%q}]}}}`, slimVal)

		case r.URL.Path == "/playerdb/FallbackUser":
			http.NotFound(w, r)

		case r.URL.Path == "/mojang/profile/FallbackUser":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"069a79f444e94726a5befca90e38aaf5","name":"FallbackUser"}`))

		case r.URL.Path == "/mojang/session/069a79f444e94726a5befca90e38aaf5":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"069a79f444e94726a5befca90e38aaf5","name":"FallbackUser","properties":[{"name":"textures","value":%q}]}`, classicVal)

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	prevSkinMC, prevNCS, prevMCS, prevMS := skinMCBaseURL, needCoolerShoesBaseURL, mcSkinsTopBaseURL, mSkinsBaseURL
	prevMineSkin, prevTrend, prevSearch := mineSkinListURL, craftyTrendingURL, craftySearchURL
	prevPDB, prevMojP, prevMojS := playerDBURL, mojangProfileURL, mojangSessionURL

	skinMCBaseURL = mockSrv.URL + "/skinmc"
	needCoolerShoesBaseURL = mockSrv.URL + "/ncs"
	mcSkinsTopBaseURL = mockSrv.URL + "/mcskins"
	mSkinsBaseURL = mockSrv.URL + "/mskins"
	mineSkinListURL = mockSrv.URL + "/mineskin/skins"
	craftyTrendingURL = mockSrv.URL + "/crafty/trending"
	craftySearchURL = mockSrv.URL + "/crafty/search"
	playerDBURL = mockSrv.URL + "/playerdb"
	mojangProfileURL = mockSrv.URL + "/mojang/profile"
	mojangSessionURL = mockSrv.URL + "/mojang/session"

	t.Cleanup(func() {
		skinMCBaseURL, needCoolerShoesBaseURL, mcSkinsTopBaseURL, mSkinsBaseURL = prevSkinMC, prevNCS, prevMCS, prevMS
		mineSkinListURL, craftyTrendingURL, craftySearchURL = prevMineSkin, prevTrend, prevSearch
		playerDBURL, mojangProfileURL, mojangSessionURL = prevPDB, prevMojP, prevMojS
	})

	ctx := context.Background()

	// 1. Tag mode "girl": MUST return themed skins from SkinMC, NCS, MCSkins.top, MSkins, and MineSkin matching title,
	// and MUST NOT call PlayerDB ("girl" -> Steve) or Crafty username search.
	girlRes, err := SearchOnlineSkinsWithOptions(ctx, "girl", "all", "tag", 1)
	if err != nil {
		t.Fatalf("tag search failed: %v", err)
	}
	if playerLookupCallsForGirl.Load() != 0 {
		t.Fatalf("expected zero player IGN lookups for tag search 'girl', got %d", playerLookupCallsForGirl.Load())
	}
	seenSources := map[string]int{}
	for _, s := range girlRes.Skins {
		seenSources[s.Source]++
		if s.Source == "player" || s.Source == "crafty" {
			t.Fatalf("did not expect player/crafty in themed tag search, got %+v", s)
		}
		if s.Source == "ncs" && s.Name == "Trending Shoe" {
			t.Fatalf("NCS ignored search query and returned trending skin: %+v", s)
		}
		if s.Source == "mineskin" && !strings.Contains(strings.ToLower(s.Name), "girl") {
			t.Fatalf("mineskin unrelated/null skin leaked into 'girl' search: %+v", s)
		}
	}
	for _, wantSrc := range []string{"skinmc", "ncs", "mcskins", "mskins", "mineskin"} {
		if seenSources[wantSrc] == 0 {
			t.Fatalf("expected at least 1 skin from %q, got counts=%+v", wantSrc, seenSources)
		}
	}

	// 2. Trending default (empty query, all sites): interleaves all trending catalogs including Crafty.
	trendRes, err := SearchOnlineSkinsWithOptions(ctx, "", "all", "", 1)
	if err != nil {
		t.Fatalf("trending search failed: %v", err)
	}
	hasCrafty := false
	for _, s := range trendRes.Skins {
		if s.Source == "crafty" && s.Name == "TopCrafty" {
			hasCrafty = true
		}
	}
	if !hasCrafty {
		t.Fatalf("expected Crafty trending item in default showcase, got %+v", trendRes.Skins)
	}

	// 3. Username lookup in "all" mode + PlayerDB -> Mojang fallback + explicit source filters
	kurisuRes, err := SearchOnlineSkinsWithOptions(ctx, "Kurisu", "all", "", 1)
	if err != nil {
		t.Fatalf("Kurisu search failed: %v", err)
	}
	if len(kurisuRes.Skins) == 0 || kurisuRes.Skins[0].Source != "player" || kurisuRes.Skins[0].Name != "Kurisu" || kurisuRes.Skins[0].Variant != "slim" {
		t.Fatalf("expected exact Mojang/PlayerDB slim match first for Kurisu, got %+v", kurisuRes.Skins)
	}

	fbRes, err := SearchOnlineSkinsWithOptions(ctx, "FallbackUser", "player", "", 1)
	if err != nil {
		t.Fatalf("player-only fallback search failed: %v", err)
	}
	if len(fbRes.Skins) != 1 || fbRes.Skins[0].TextureHash != hashMojang || fbRes.Skins[0].Variant != "classic" {
		t.Fatalf("unexpected Mojang fallback result: %+v", fbRes.Skins)
	}

	// 4. Individual per-site source filters + verify MSkins preview replacement rule
	msTrend, mErr := SearchOnlineSkinsWithOptions(ctx, "", "mskins", "", 1)
	if mErr != nil || len(msTrend.Skins) < 2 {
		t.Fatalf("expected 2 mskins trending items, got err=%v items=%+v", mErr, msTrend.Skins)
	}
	if !strings.HasPrefix(msTrend.Skins[0].PreviewURL, "/api/skins/preview?url=") || msTrend.Skins[0].FallbackPreviewURL != "" {
		t.Fatalf("expected /render/full/350/ MSkins item to use /api/skins/preview with empty fallback, got %+v", msTrend.Skins[0])
	}
	if !strings.Contains(msTrend.Skins[1].PreviewURL, "/uploads/preview3d/") || !strings.HasPrefix(msTrend.Skins[1].FallbackPreviewURL, "/api/skins/preview?url=") {
		t.Fatalf("expected /uploads/preview3d/ MSkins item with /api/skins/preview fallback, got %+v", msTrend.Skins[1])
	}

	for _, src := range []string{"skinmc", "ncs", "mcskins", "mskins"} {
		singleRes, sErr := SearchOnlineSkinsWithOptions(ctx, "girl", src, "tag", 1)
		if sErr != nil {
			t.Fatalf("source %q failed: %v", src, sErr)
		}
		if len(singleRes.Skins) == 0 || singleRes.Skins[0].Source != src {
			t.Fatalf("source %q returned unexpected skins: %+v", src, singleRes.Skins)
		}
	}
}

func TestDownloadOnlineSkinPNGValidationAndFetch(t *testing.T) {
	pngBytes := makeTestPNG(t, 64, 64, color.NRGBA{R: 50, G: 180, B: 220, A: 255})
	validHash := "7efdaf465b2d8df1a5cd5a582948e838abf34c379221c4494a7605e3918115b6"
	skinMCUUID := "afe94bd2-196c-4c2e-8216-929252710dd3"

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/texture/" + validHash,
			"/api/v1/renders/skins/" + skinMCUUID + "/skin",
			"/skins/64478/download",
			"/assets/images/skin/hoodiegirl.png",
			"/en/skin/Girl-3XP2x/download":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	prevBase := mojangTextureBaseURL
	prevSkinMC, prevNCS, prevMCS, prevMS := skinMCBaseURL, needCoolerShoesBaseURL, mcSkinsTopBaseURL, mSkinsBaseURL
	mojangTextureBaseURL = mockSrv.URL + "/texture"
	skinMCBaseURL = mockSrv.URL
	needCoolerShoesBaseURL = mockSrv.URL
	mcSkinsTopBaseURL = mockSrv.URL
	mSkinsBaseURL = mockSrv.URL
	t.Cleanup(func() {
		mojangTextureBaseURL = prevBase
		skinMCBaseURL, needCoolerShoesBaseURL, mcSkinsTopBaseURL, mSkinsBaseURL = prevSkinMC, prevNCS, prevMCS, prevMS
	})

	// Reject SSRF / invalid inputs
	for _, bad := range []struct {
		hash string
		url  string
	}{
		{"../etc/passwd", ""},
		{"", "http://127.0.0.1:9/secret.png"},
		{"", "https://evil.example/skin.png"},
		{"", "https://skinmc.net/../../etc/passwd"},
		{"", "http://skinmc.net/api/v1/renders/skins/" + skinMCUUID + "/skin"},
	} {
		if _, err := DownloadOnlineSkinPNG(context.Background(), bad.hash, bad.url); err == nil {
			t.Fatalf("expected error for disallowed input hash=%q url=%q", bad.hash, bad.url)
		}
	}

	// Accept valid Mojang hash + all 4 allowlisted catalog download URLs
	for _, okCase := range []struct {
		hash string
		url  string
	}{
		{validHash, ""},
		{"", mockSrv.URL + "/api/v1/renders/skins/" + skinMCUUID + "/skin"},
		{"", mockSrv.URL + "/skins/64478/download"},
		{"", mockSrv.URL + "/assets/images/skin/hoodiegirl.png"},
		{"", mockSrv.URL + "/en/skin/Girl-3XP2x/download"},
	} {
		got, err := DownloadOnlineSkinPNG(context.Background(), okCase.hash, okCase.url)
		if err != nil {
			t.Fatalf("DownloadOnlineSkinPNG failed for hash=%q url=%q: %v", okCase.hash, okCase.url, err)
		}
		if !bytes.Equal(got, pngBytes) {
			t.Fatalf("downloaded PNG bytes mismatch (%d vs %d)", len(got), len(pngBytes))
		}
	}
}
