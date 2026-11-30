package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/network"
	"github.com/mkkurisu/sekailab-mc/internal/portable"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

func TestPortableArchiveAndPackageEndpointsEndToEnd(t *testing.T) {
	t.Setenv("SEKAILAB_SYSTEM_LANG", "tr")
	t.Setenv("SEKAILAB_ARCHIVE_DIR", filepath.Join(t.TempDir(), "ArchiveRoot"))

	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Shutdown(t.Context())
	})

	// 1. Check /api/archive/info creates fixed Turkish subfolders
	resp, err := http.Get(ts.URL + "/api/archive/info")
	if err != nil {
		t.Fatal(err)
	}
	var archPayload struct {
		SystemLanguage string `json:"systemLanguage"`
		Dirs           struct {
			Root    string `json:"root"`
			Servers string `json:"servers"`
			Mods    string `json:"mods"`
			Skins   string `json:"skins"`
		} `json:"dirs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&archPayload); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if archPayload.SystemLanguage != "tr" || !strings.HasSuffix(archPayload.Dirs.Servers, "Sunucular") {
		t.Fatalf("unexpected archive info: %+v", archPayload)
	}

	// Seed a server with files to export as .slsf
	srvDir := filepath.Join(store.ServersDir(), "pkg-srv")
	_ = os.MkdirAll(filepath.Join(srvDir, "world"), 0o755)
	_ = os.MkdirAll(filepath.Join(srvDir, "plugins"), 0o755)
	_ = os.WriteFile(filepath.Join(srvDir, "server.properties"), []byte("motd=PortableTest\n"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "world", "level.dat"), []byte("WORLD-BYTES"), 0o644)
	_ = os.WriteFile(filepath.Join(srvDir, "plugins", "demo.jar"), []byte("JAR-BYTES"), 0o644)
	inst := models.ServerInstance{
		ID:          "pkg-srv",
		Name:        "Portable Test",
		Engine:      models.EnginePaper,
		MCVersion:   "1.21.4",
		JavaPort:    25565,
		BedrockPort: 19132,
		MemoryMB:    1024,
		JVMPreset:   models.JVMStandard,
		ActiveWorld: "world",
		Path:        srvDir,
	}
	if err := store.SaveInstance(inst); err != nil {
		t.Fatal(err)
	}

	// 2. Start streaming .slsf export
	expResp, err := http.Post(ts.URL+"/api/servers/pkg-srv/packages/export", "application/json", strings.NewReader(`{"type":"slsf"}`))
	if err != nil {
		t.Fatal(err)
	}
	if expResp.StatusCode != http.StatusAccepted {
		expResp.Body.Close()
		t.Fatalf("expected 202 Accepted on export, got %d", expResp.StatusCode)
	}
	var expJob portable.JobStatus
	_ = json.NewDecoder(expResp.Body).Decode(&expJob)
	expResp.Body.Close()

	// Poll /api/packages/jobs/{jobId}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		jr, err := http.Get(ts.URL + "/api/packages/jobs/" + expJob.ID)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.NewDecoder(jr.Body).Decode(&expJob)
		jr.Body.Close()
		if expJob.Done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !expJob.Done || expJob.Error != "" || expJob.Percent != 100 {
		t.Fatalf("export job failed: %+v", expJob)
	}

	// 3. Download exported .slsf without gzip Content-Encoding
	dlResp, err := http.Get(ts.URL + "/api/packages/jobs/" + expJob.ID + "/download")
	if err != nil {
		t.Fatal(err)
	}
	if dlResp.Header.Get("Content-Encoding") == "gzip" {
		dlResp.Body.Close()
		t.Fatal("expected binary package download not to be gzipped")
	}
	pkgBytes, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if len(pkgBytes) == 0 {
		t.Fatal("downloaded empty .slsf package")
	}

	// 4. Multipart import via streaming MultipartReader
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("name", "Imported Copy")
	fw, err := mw.CreateFormFile("file", expJob.Filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(pkgBytes)
	_ = mw.Close()

	impReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/packages/import", &mpBuf)
	impReq.Header.Set("Content-Type", mw.FormDataContentType())
	impResp, err := http.DefaultClient.Do(impReq)
	if err != nil {
		t.Fatal(err)
	}
	if impResp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(impResp.Body)
		impResp.Body.Close()
		t.Fatalf("expected 202 Accepted on import, got %d: %s", impResp.StatusCode, string(body))
	}
	var impJob portable.JobStatus
	_ = json.NewDecoder(impResp.Body).Decode(&impJob)
	impResp.Body.Close()

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		jr, err := http.Get(ts.URL + "/api/packages/jobs/" + impJob.ID)
		if err != nil {
			t.Fatal(err)
		}
		_ = json.NewDecoder(jr.Body).Decode(&impJob)
		jr.Body.Close()
		if impJob.Done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !impJob.Done || impJob.Error != "" || impJob.ServerID == "" || impJob.ServerName != "Imported Copy" {
		t.Fatalf("import job failed: %+v", impJob)
	}
	if _, err := os.Stat(filepath.Join(store.ServersDir(), impJob.ServerID, "world", "level.dat")); err != nil {
		t.Fatalf("expected imported world extracted on disk: %v", err)
	}
}

var _ = httptest.DefaultRemoteAddr
