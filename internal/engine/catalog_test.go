package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

func TestEffectiveCrossPlayMCVersion(t *testing.T) {
	if got := effectiveCrossPlayMCVersion(models.EngineNeoForge, "21.4.124-beta"); got != "1.21.4" {
		t.Fatalf("expected 1.21.4, got %q", got)
	}
	if got := effectiveCrossPlayMCVersion(models.EngineNeoForge, "21.0.167-beta"); got != "1.21" {
		t.Fatalf("expected 1.21, got %q", got)
	}
	if got := effectiveCrossPlayMCVersion(models.EngineFabric, "26.2"); got != "26.2" {
		t.Fatalf("expected 26.2, got %q", got)
	}
	if got := effectiveCrossPlayMCVersion(models.EnginePaper, "1.21.4"); got != "1.21.4" {
		t.Fatalf("expected 1.21.4, got %q", got)
	}
}

func TestExtractSortedPaperVersions(t *testing.T) {
	groups := map[string][]string{
		"1.20": {"1.20.4", "1.20.6"},
		"1.21": {"1.21", "1.21.4", "1.21.11-rc3", "1.21.11", "1.21.9-pre4"},
		"26.1": {"26.1.1", "26.1.2"},
		"26.2": {"26.2-rc-2", "26.2"},
		"26.3": {"26.3-rc-3", "26.3"},
	}

	got := extractSortedPaperVersions(groups)
	want := []string{
		"26.3",
		"26.2",
		"26.1.2",
		"26.1.1",
		"1.21.11",
		"1.21.4",
		"1.21",
		"1.20.6",
		"1.20.4",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected sorted versions:\n got: %v\nwant: %v", got, want)
	}
}

func TestRefreshManagedPackagesAutoUpdatesAndRemovesDuplicates(t *testing.T) {
	var geyserBuild atomic.Int32
	geyserBuild.Store(1050)
	var viaVer atomic.Value
	viaVer.Store("5.1.0")
	var downloadHits atomic.Int32

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		build := geyserBuild.Load()
		via := viaVer.Load().(string)
		switch r.URL.Path {
		case "/v2/projects/geyser/versions/latest/builds/latest":
			_, _ = fmt.Fprintf(w, `{"version":"2.7.0","build":%d}`, build)
		case "/v2/projects/floodgate/versions/latest/builds/latest":
			_, _ = w.Write([]byte(`{"version":"2.2.4","build":116}`))
		case "/v2/projects/geyser/versions/latest/builds/latest/downloads/spigot":
			downloadHits.Add(1)
			w.Header().Set("Content-Type", "application/java-archive")
			_, _ = fmt.Fprintf(w, "geyser-%d", build)
		case "/v2/projects/floodgate/versions/latest/builds/latest/downloads/spigot":
			downloadHits.Add(1)
			w.Header().Set("Content-Type", "application/java-archive")
			_, _ = w.Write([]byte("floodgate-116"))
		case "/v2/project/viaversion/version":
			_, _ = fmt.Fprintf(w, `[{"id":"via-%s","version_number":"%s","version_type":"release","files":[{"url":"%s/dl/ViaVersion-%s.jar","filename":"ViaVersion-%s.jar","primary":true}]}]`,
				via, via, "http://"+r.Host, via, via)
		case "/v2/project/skinsrestorer/version":
			_, _ = fmt.Fprintf(w, `[{"id":"sr-15.1","version_number":"15.1.0","version_type":"release","files":[{"url":"%s/dl/SkinsRestorer.jar","filename":"SkinsRestorer.jar","primary":true}]}]`,
				"http://"+r.Host)
		case "/dl/ViaVersion-5.1.0.jar", "/dl/ViaVersion-5.2.0.jar", "/dl/SkinsRestorer.jar":
			downloadHits.Add(1)
			w.Header().Set("Content-Type", "application/java-archive")
			_, _ = w.Write([]byte("jar-" + r.URL.Path))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	prevGeyser, prevModrinth := geyserAPIBase, modrinthAPIBase
	geyserAPIBase, modrinthAPIBase = mockSrv.URL, mockSrv.URL
	t.Cleanup(func() {
		geyserAPIBase = prevGeyser
		modrinthAPIBase = prevModrinth
	})

	allow := true
	inst := models.ServerInstance{
		ID:               "srv-test",
		Name:             "Test",
		Engine:           models.EnginePaper,
		MCVersion:        "1.21.4",
		Path:             t.TempDir(),
		AllowCustomSkins: &allow,
		CrossPlay: models.CrossPlayConfig{
			Enabled:    true,
			Floodgate:  true,
			ViaVersion: true,
		},
	}

	// 1. Initial install fetches all 4 managed plugins
	upd, err := RefreshManagedPackages(context.Background(), inst, true, nil)
	if err != nil {
		t.Fatalf("initial RefreshManagedPackages failed: %v", err)
	}
	if upd != 4 {
		t.Fatalf("expected 4 updated plugins, got %d", upd)
	}
	pluginsDir := filepath.Join(inst.Path, "plugins")
	for _, wantFile := range []string{"Geyser-spigot.jar", "floodgate-spigot.jar", "ViaVersion-5.1.0.jar", "SkinsRestorer.jar"} {
		if _, statErr := os.Stat(filepath.Join(pluginsDir, wantFile)); statErr != nil {
			t.Fatalf("expected %s to exist: %v", wantFile, statErr)
		}
	}

	// 2. Second non-forced run hits cache window and avoids unnecessary downloads
	hitsBefore := downloadHits.Load()
	upd2, err := RefreshManagedPackages(context.Background(), inst, false, nil)
	if err != nil {
		t.Fatalf("cached RefreshManagedPackages failed: %v", err)
	}
	if upd2 != 0 || downloadHits.Load() != hitsBefore {
		t.Fatalf("expected 0 cached downloads, got upd=%d hitsDelta=%d", upd2, downloadHits.Load()-hitsBefore)
	}

	// 3. Upgrade Geyser build and ViaVersion version -> old ViaVersion-5.1.0.jar must be deleted
	geyserBuild.Store(1055)
	viaVer.Store("5.2.0")
	upd3, err := RefreshManagedPackages(context.Background(), inst, true, nil)
	if err != nil {
		t.Fatalf("upgrade RefreshManagedPackages failed: %v", err)
	}
	if upd3 < 2 {
		t.Fatalf("expected at least 2 updated plugins on bump, got %d", upd3)
	}
	if _, statErr := os.Stat(filepath.Join(pluginsDir, "ViaVersion-5.1.0.jar")); !os.IsNotExist(statErr) {
		t.Fatalf("expected stale ViaVersion-5.1.0.jar to be removed")
	}
	if _, statErr := os.Stat(filepath.Join(pluginsDir, "ViaVersion-5.2.0.jar")); statErr != nil {
		t.Fatalf("expected new ViaVersion-5.2.0.jar to exist: %v", statErr)
	}
}

func TestRefreshManagedPackagesConcurrentAndFastTimeoutOnSlowNetwork(t *testing.T) {
	prevPerReq, prevOverall := preStartPerRequestTimeout, preStartOverallTimeout
	preStartPerRequestTimeout = 150 * time.Millisecond
	preStartOverallTimeout = 350 * time.Millisecond
	t.Cleanup(func() {
		preStartPerRequestTimeout = prevPerReq
		preStartOverallTimeout = prevOverall
	})

	srvDir := t.TempDir()
	pluginsDir := filepath.Join(srvDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existingJars := map[string]string{
		"Geyser-spigot.jar":    "local-geyser",
		"floodgate-spigot.jar": "local-floodgate",
		"ViaVersion-5.1.0.jar": "local-via",
		"SkinsRestorer.jar":    "local-sr",
	}
	for name, content := range existingJars {
		if err := os.WriteFile(filepath.Join(pluginsDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	saveManagedManifest(srvDir, ManagedPackageManifest{
		LastCheckedAt: time.Now().UTC().Add(-24 * time.Hour),
		Packages: map[string]ManagedPackageEntry{
			"geyser":        {ID: "geyser", Version: "2.7.0#1050", Filename: "Geyser-spigot.jar"},
			"floodgate":     {ID: "floodgate", Version: "2.2.4#116", Filename: "floodgate-spigot.jar"},
			"viaversion":    {ID: "viaversion", Version: "via-5.1.0", Filename: "ViaVersion-5.1.0.jar"},
			"skinsrestorer": {ID: "skinsrestorer", Version: "sr-15.1", Filename: "SkinsRestorer.jar"},
		},
	})

	var stallAll atomic.Bool
	stallAll.Store(true)
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if stallAll.Load() {
			<-r.Context().Done()
			return
		}
		switch r.URL.Path {
		case "/v2/projects/geyser/versions/latest/builds/latest":
			_, _ = w.Write([]byte(`{"version":"2.7.0","build":1050}`))
		case "/v2/projects/floodgate/versions/latest/builds/latest":
			_, _ = w.Write([]byte(`{"version":"2.2.4","build":116}`))
		default:
			// ViaVersion and SkinsRestorer stall while Geyser & Floodgate succeed fast.
			<-r.Context().Done()
		}
	}))
	defer mockSrv.Close()

	prevGeyser, prevModrinth := geyserAPIBase, modrinthAPIBase
	geyserAPIBase, modrinthAPIBase = mockSrv.URL, mockSrv.URL
	t.Cleanup(func() {
		geyserAPIBase = prevGeyser
		modrinthAPIBase = prevModrinth
	})

	allow := true
	inst := models.ServerInstance{
		ID:               "srv-slow-net",
		Name:             "SlowNetTest",
		Engine:           models.EnginePaper,
		MCVersion:        "1.21.4",
		Path:             srvDir,
		AllowCustomSkins: &allow,
		CrossPlay: models.CrossPlayConfig{
			Enabled:    true,
			Floodgate:  true,
			ViaVersion: true,
		},
	}

	// 1. All endpoints stalled: must return promptly within bounded overall deadline and preserve local JARs.
	start := time.Now()
	upd, err := RefreshManagedPackages(context.Background(), inst, false, nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected timeout error when all update endpoints stall")
	}
	if upd != 0 {
		t.Fatalf("expected 0 updates on stalled network, got %d", upd)
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("pre-start update check took too long on stalled network: %v", elapsed)
	}
	for name, wantContent := range existingJars {
		got, rErr := os.ReadFile(filepath.Join(pluginsDir, name))
		if rErr != nil || string(got) != wantContent {
			t.Fatalf("expected local JAR %s preserved (%q), got %q err=%v", name, wantContent, string(got), rErr)
		}
	}

	// 2. Partial slowness (Geyser/Floodgate up, Modrinth stalled): completes under overall deadline without failing.
	stallAll.Store(false)
	start = time.Now()
	_, err = RefreshManagedPackages(context.Background(), inst, false, nil)
	elapsed = time.Since(start)
	if err != nil {
		t.Fatalf("expected nil error when Geyser succeeds and optional checks time out, got: %v", err)
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("partial slowness check exceeded bounded deadline: %v", elapsed)
	}
}
