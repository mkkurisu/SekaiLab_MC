package addons

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

func overrideStoreBases(t *testing.T, tsURL string) {
	t.Helper()
	origHangar := hangarAPIBase
	origSpiget := spigetAPIBase
	origCF := curseforgeAPIBase
	origGH := githubAPIBase

	hangarAPIBase = tsURL + "/hangar"
	spigetAPIBase = tsURL + "/spiget"
	curseforgeAPIBase = tsURL + "/cf"
	githubAPIBase = tsURL + "/gh"

	t.Cleanup(func() {
		hangarAPIBase = origHangar
		spigetAPIBase = origSpiget
		curseforgeAPIBase = origCF
		githubAPIBase = origGH
	})
}

func TestHangarSearchAndInstall(t *testing.T) {
	jarBytes := createNestedJarBytes(t, map[string]string{
		"plugin.yml": "name: MiniMOTD\nversion: 2.1.0\napi-version: \"1.21\"\n",
	})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/hangar/projects":
			if r.URL.Query().Get("platformVersion") != "" {
				http.Error(w, `{"message":"[platformVersion] are invalid parameters/filters for this request"}`, http.StatusBadRequest)
				return
			}
			ver := r.URL.Query().Get("version")
			if ver != "" && ver != "1.21.4" {
				if ver == "99.99-err" {
					http.Error(w, "bad filter", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"pagination": map[string]int{"count": 0, "limit": 20, "offset": 0},
					"result":     []map[string]any{},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pagination": map[string]int{"count": 1, "limit": 20, "offset": 0},
				"result": []map[string]any{
					{
						"name":        "MiniMOTD",
						"namespace":   map[string]string{"owner": "jpenilla", "slug": "MiniMOTD"},
						"stats":       map[string]int{"downloads": 99000},
						"category":    "admin_tools",
						"description": "MOTD plugin",
						"supportedPlatforms": map[string][]string{
							"PAPER": {"1.21.4"},
						},
					},
				},
			})
		case r.URL.Path == "/hangar/projects/jpenilla/MiniMOTD/versions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]any{
					{
						"name": "2.1.0",
						"downloads": map[string]any{
							"PAPER": map[string]any{
								"fileInfo":    map[string]string{"name": "minimotd-paper-2.1.0.jar"},
								"downloadUrl": ts.URL + "/files/minimotd-paper-2.1.0.jar",
							},
						},
						"platformDependencies": map[string][]string{"PAPER": {"1.21.4"}},
					},
				},
			})
		case r.URL.Path == "/files/minimotd-paper-2.1.0.jar":
			w.Header().Set("Content-Type", "application/java-archive")
			_, _ = w.Write(jarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	overrideStoreBases(t, ts.URL)

	res, err := SearchAddons(context.Background(), "hangar", "", "minimotd", "plugin", "paper", "1.21.4", 10)
	if err != nil {
		t.Fatalf("SearchAddons(hangar) failed: %v", err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Source != "hangar" || res.Hits[0].ProjectID != "jpenilla/MiniMOTD" {
		t.Fatalf("unexpected hangar hits: %+v", res.Hits)
	}

	// Verify graceful fallback when a versioned query returns 0 hits or 400
	if fbEmpty, err := SearchAddons(context.Background(), "hangar", "", "minimotd", "plugin", "paper", "99.99-empty", 10); err != nil || len(fbEmpty.Hits) != 1 {
		t.Fatalf("expected fallback hits for empty versioned response, got err=%v hits=%d", err, len(fbEmpty.Hits))
	}
	if fbErr, err := SearchAddons(context.Background(), "hangar", "", "minimotd", "plugin", "paper", "99.99-err", 10); err != nil || len(fbErr.Hits) != 1 {
		t.Fatalf("expected fallback hits after 400 on versioned query, got err=%v hits=%d", err, len(fbErr.Hits))
	}

	srvDir := t.TempDir()
	inst := models.ServerInstance{ID: "p1", Engine: models.EnginePaper, MCVersion: "1.21.4", Path: srvDir}
	dlRes, err := InstallHangarProject(context.Background(), inst, "jpenilla/MiniMOTD", "plugin")
	if err != nil {
		t.Fatalf("InstallHangarProject failed: %v", err)
	}
	if len(dlRes.Installed) == 0 {
		t.Fatalf("expected installed artifact, got %+v", dlRes)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "plugins", "minimotd-paper-2.1.0.jar")); err != nil {
		t.Fatalf("expected jar in plugins/: %v", err)
	}
}

func TestSpigetSearchAndExternalGitHubInstall(t *testing.T) {
	jarBytes := createNestedJarBytes(t, map[string]string{
		"plugin.yml": "name: SpigetPlugin\nversion: 1.0.0\napi-version: \"1.21\"\n",
	})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/spiget/search/resources/"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":             555,
					"name":           "SpigetPlugin &amp; Co",
					"tag":            "Cool &quot;Spigot&quot; plugin &amp; tools",
					"downloads":      12345,
					"external":       true,
					"premium":        false,
					"testedVersions": []string{"1.21"},
					"author":         map[string]string{"name": "Kurisu"},
					"file":           map[string]string{"type": "external", "externalUrl": "https://github.com/Kurisu/SpigetPlugin/releases/latest"},
				},
			})
		case r.URL.Path == "/spiget/resources/555":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       555,
				"name":     "SpigetPlugin",
				"external": true,
				"premium":  false,
				"file":     map[string]string{"type": "external", "externalUrl": "https://github.com/Kurisu/SpigetPlugin/releases/latest"},
			})
		case r.URL.Path == "/gh/repos/Kurisu/SpigetPlugin/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.0.0",
				"assets": []map[string]string{
					{"name": "SpigetPlugin-bukkit-1.0.0.jar", "browser_download_url": ts.URL + "/files/SpigetPlugin-bukkit-1.0.0.jar"},
				},
			})
		case r.URL.Path == "/files/SpigetPlugin-bukkit-1.0.0.jar":
			_, _ = w.Write(jarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	overrideStoreBases(t, ts.URL)

	res, err := SearchAddons(context.Background(), "spiget", "", "spigetplugin", "plugin", "paper", "1.21.4", 10)
	if err != nil {
		t.Fatalf("SearchAddons(spiget) failed: %v", err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Source != "spiget" || !res.Hits[0].External {
		t.Fatalf("unexpected spiget hits: %+v", res.Hits)
	}
	if res.Hits[0].Title != "SpigetPlugin & Co" || res.Hits[0].Description != `Cool "Spigot" plugin & tools` {
		t.Fatalf("expected HTML entities unescaped in Spiget hit, got title=%q desc=%q", res.Hits[0].Title, res.Hits[0].Description)
	}

	srvDir := t.TempDir()
	inst := models.ServerInstance{ID: "p2", Engine: models.EnginePaper, MCVersion: "1.21.4", Path: srvDir}
	if _, err := InstallSpigetResource(context.Background(), inst, "555", "plugin"); err != nil {
		t.Fatalf("InstallSpigetResource failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "plugins", "SpigetPlugin-bukkit-1.0.0.jar")); err != nil {
		t.Fatalf("expected external GitHub jar in plugins/: %v", err)
	}
}

func TestCurseForgeSearchAndInstall(t *testing.T) {
	modJar := createNestedJarBytes(t, map[string]string{
		"fabric.mod.json": `{"id":"sodium-test","name":"Sodium Test","version":"0.6.0"}`,
	})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "" && strings.HasPrefix(r.URL.Path, "/cf/") {
			http.Error(w, "missing key", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/cf/mods/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":            394468,
						"name":          "Sodium Test",
						"slug":          "sodium-test",
						"summary":       "Fast renderer",
						"downloadCount": 500000,
						"links":         map[string]string{"websiteUrl": "https://www.curseforge.com/minecraft/mc-mods/sodium"},
						"authors":       []map[string]string{{"name": "jellysquid3"}},
					},
				},
				"pagination": map[string]int{"resultCount": 1, "totalCount": 1},
			})
		case "/cf/mods/394468/files":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":           6123456,
						"displayName":  "sodium-fabric-0.6.0.jar",
						"fileName":     "sodium-fabric-0.6.0.jar",
						"releaseType":  1,
						"downloadUrl":  ts.URL + "/files/sodium-fabric-0.6.0.jar",
						"gameVersions": []string{"1.21.4", "Fabric"},
					},
				},
			})
		case "/files/sodium-fabric-0.6.0.jar":
			_, _ = w.Write(modJar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	overrideStoreBases(t, ts.URL)

	srvDir := t.TempDir()
	inst := models.ServerInstance{ID: "f1", Engine: models.EngineFabric, MCVersion: "1.21.4", Path: srvDir}

	if _, err := InstallCurseForgeMod(context.Background(), "", inst, "394468", "mod"); err == nil {
		t.Fatal("expected error when CurseForge API key is empty")
	}

	res, err := SearchAddons(context.Background(), "curseforge", "cf-test-key", "sodium", "mod", "fabric", "1.21.4", 10)
	if err != nil {
		t.Fatalf("SearchAddons(curseforge) failed: %v", err)
	}
	if len(res.Hits) != 1 || res.Hits[0].Source != "curseforge" {
		t.Fatalf("unexpected curseforge hits: %+v", res.Hits)
	}

	if _, err := InstallCurseForgeMod(context.Background(), "cf-test-key", inst, "394468", "mod"); err != nil {
		t.Fatalf("InstallCurseForgeMod failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "mods", "sodium-fabric-0.6.0.jar")); err != nil {
		t.Fatalf("expected CurseForge mod in mods/: %v", err)
	}
}

func TestInstallAddonFromURLAndHTMLRejection(t *testing.T) {
	rpBytes := createNestedJarBytes(t, map[string]string{
		"manifest.json": `{
			"format_version": 2,
			"header": {"name": "URL Skin RP", "uuid": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", "version": [1,0,0]},
			"modules": [{"type": "resources", "uuid": "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", "version": [1,0,0]}]
		}`,
	})
	var mcaddonBuf = createNestedZipOfBytes(t, map[string][]byte{
		"url_rp.mcpack": rpBytes,
	})
	pnxJar := createNestedJarBytes(t, map[string]string{
		"nukkit.yml": "name: PnxSample\nversion: 1.0\napi: [\"2.0.0\"]\n",
	})

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/addon.mcaddon":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(mcaddonBuf)
		case "/gh/repos/Example/PNXPlugin/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.0",
				"assets": []map[string]string{
					{"name": "pnx-sample.jar", "browser_download_url": ts.URL + "/files/pnx-sample.jar"},
				},
			})
		case "/files/pnx-sample.jar":
			_, _ = w.Write(pnxJar)
		case "/html-page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Cloudflare Challenge</body></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	overrideStoreBases(t, ts.URL)

	bdsDir := t.TempDir()
	bdsInst := models.ServerInstance{ID: "bds1", Engine: models.EngineBDS, ActiveWorld: "Bedrock level", Path: bdsDir}
	if _, err := InstallAddonFromURL(context.Background(), bdsInst, ts.URL+"/addon.mcaddon", ""); err != nil {
		t.Fatalf("InstallAddonFromURL(.mcaddon) failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bdsDir, "resource_packs", "addon", "manifest.json")); err != nil {
		t.Fatalf("expected unpacked .mcpack in BDS resource_packs/addon/: %v", err)
	}

	pnxDir := t.TempDir()
	pnxInst := models.ServerInstance{ID: "pnx1", Engine: models.EnginePowerNukkitX, Path: pnxDir}
	if _, err := InstallAddonFromURL(context.Background(), pnxInst, "https://github.com/Example/PNXPlugin/releases/latest", ""); err != nil {
		t.Fatalf("InstallAddonFromURL(GitHub PNX) failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pnxDir, "plugins", "pnx-sample.jar")); err != nil {
		t.Fatalf("expected PNX jar in plugins/: %v", err)
	}

	if _, err := InstallAddonFromURL(context.Background(), pnxInst, ts.URL+"/html-page", ""); err == nil {
		t.Fatal("expected HTML response to be rejected")
	}
}
