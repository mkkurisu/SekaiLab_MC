package api

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/network"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
	"github.com/gorilla/websocket"
)

func TestAPIHealthAuthAndServerCRUD(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<html>ok</html>")},
	}
	srv := NewServer(store, mgr, playit, staticFS)

	// 1. Loopback health check
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 health, got %d", rec.Code)
	}

	// 2. Remote request without token must be rejected
	reqRemote := httptest.NewRequest(http.MethodGet, "/api/servers", nil)
	reqRemote.RemoteAddr = "192.168.1.50:54321"
	recRemote := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRemote, reqRemote)
	if recRemote.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated remote request, got %d", recRemote.Code)
	}

	// 3. Remote request with valid token succeeds
	reqRemoteOK := httptest.NewRequest(http.MethodGet, "/api/servers", nil)
	reqRemoteOK.RemoteAddr = "192.168.1.50:54321"
	reqRemoteOK.Header.Set("X-Sekai-Token", store.GetConfig().PairingToken)
	recRemoteOK := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRemoteOK, reqRemoteOK)
	if recRemoteOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated remote request, got %d", recRemoteOK.Code)
	}

	// 4. Create and list server locally
	body, _ := json.Marshal(models.ServerInstance{
		Name:         "API Test Server",
		Engine:       models.EnginePaper,
		MCVersion:    "1.21.4",
		MemoryMB:     2048,
		EULAAccepted: true,
	})
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/servers", bytes.NewReader(body))
	reqCreate.RemoteAddr = "127.0.0.1:54321"
	recCreate := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 create, got %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created models.ServerInstance
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("expected created server ID, got %+v (%v)", created, err)
	}

	// 5. Delete created server and verify it is removed from list
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/servers/"+created.ID, nil)
	reqDel.RemoteAddr = "127.0.0.1:54321"
	recDel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("expected 200 delete, got %d: %s", recDel.Code, recDel.Body.String())
	}

	reqList := httptest.NewRequest(http.MethodGet, "/api/servers", nil)
	reqList.RemoteAddr = "127.0.0.1:54321"
	recList := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("expected 200 list after delete, got %d", recList.Code)
	}
	var remaining []models.ServerInstance
	if err := json.Unmarshal(recList.Body.Bytes(), &remaining); err != nil {
		t.Fatal(err)
	}
	for _, item := range remaining {
		if item.ID == created.ID {
			t.Fatalf("deleted server %s still present in list", created.ID)
		}
	}
}

func TestAPIP2PAndPinggyStatusRoutes(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}})

	// 1. P2P idle status
	reqP2P := httptest.NewRequest(http.MethodGet, "/api/network/p2p/status", nil)
	reqP2P.RemoteAddr = "127.0.0.1:54321"
	recP2P := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recP2P, reqP2P)
	if recP2P.Code != http.StatusOK {
		t.Fatalf("GET p2p status failed: %d %s", recP2P.Code, recP2P.Body.String())
	}
	var p2pSt models.P2PState
	if err := json.Unmarshal(recP2P.Body.Bytes(), &p2pSt); err != nil || p2pSt.Running {
		t.Fatalf("unexpected p2p status: %+v (%v)", p2pSt, err)
	}

	// 2. Pinggy idle status
	reqPinggy := httptest.NewRequest(http.MethodGet, "/api/network/pinggy/status", nil)
	reqPinggy.RemoteAddr = "127.0.0.1:54321"
	recPinggy := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPinggy, reqPinggy)
	if recPinggy.Code != http.StatusOK {
		t.Fatalf("GET pinggy status failed: %d %s", recPinggy.Code, recPinggy.Body.String())
	}
	var pgSt models.PinggyState
	if err := json.Unmarshal(recPinggy.Body.Bytes(), &pgSt); err != nil || pgSt.Running {
		t.Fatalf("unexpected pinggy status: %+v (%v)", pgSt, err)
	}

	// 3. Reject invalid P2P room code immediately with 400
	reqBadJoin := httptest.NewRequest(http.MethodPost, "/api/network/p2p/join", bytes.NewReader([]byte(`{"roomCode":"BAD"}`)))
	reqBadJoin.RemoteAddr = "127.0.0.1:54321"
	recBadJoin := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBadJoin, reqBadJoin)
	if recBadJoin.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid roomCode, got %d: %s", recBadJoin.Code, recBadJoin.Body.String())
	}

	// 4. P2P stop works cleanly when idle
	reqStop := httptest.NewRequest(http.MethodPost, "/api/network/p2p/stop", nil)
	reqStop.RemoteAddr = "127.0.0.1:54321"
	recStop := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recStop, reqStop)
	if recStop.Code != http.StatusOK {
		t.Fatalf("POST p2p stop failed: %d", recStop.Code)
	}

	// 5. PortWarp status route works cleanly when idle
	reqPW := httptest.NewRequest(http.MethodGet, "/api/network/portwarp/status", nil)
	reqPW.RemoteAddr = "127.0.0.1:54321"
	recPW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPW, reqPW)
	if recPW.Code != http.StatusOK {
		t.Fatalf("GET portwarp status failed: %d %s", recPW.Code, recPW.Body.String())
	}
	var pwSt models.PortwarpState
	if err := json.Unmarshal(recPW.Body.Bytes(), &pwSt); err != nil || pwSt.DashboardURL == "" {
		t.Fatalf("unexpected portwarp status: %+v (%v)", pwSt, err)
	}
}

func TestServerShutdownClosesListenerAndWebSocketsFast(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}

	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()

	_, err = store.UpdateConfig(func(cfg *models.AppConfig) {
		cfg.BindAddress = "127.0.0.1"
		cfg.APIPort = port
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := engine.NewManager(store)
	created, err := mgr.CreateServer(models.ServerInstance{
		Name:         "Shutdown Test Server",
		Engine:       models.EnginePaper,
		MCVersion:    "1.21.4",
		MemoryMB:     1024,
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}})
	if err := srv.StartListening(); err != nil {
		t.Fatalf("StartListening failed: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Shutdown(context.Background())
	})

	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/api/ws/console/%s", port, created.ID)
	wsConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("websocket dial failed: %v", err)
	}
	defer wsConn.Close()

	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := wsConn.ReadMessage(); err != nil {
		t.Fatalf("expected initial history message over websocket, got %v", err)
	}

	t0 := time.Now()
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown returned error: %v", err)
	}
	if elapsed := time.Since(t0); elapsed >= 2*time.Second {
		t.Fatalf("expected Shutdown to finish in <2s, took %v", elapsed)
	}

	_ = wsConn.SetReadDeadline(time.Now().Add(1 * time.Second))
	if _, _, err := wsConn.ReadMessage(); err == nil {
		t.Fatal("expected active websocket connection to close during Shutdown")
	}

	if conn, dErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond); dErr == nil {
		_ = conn.Close()
		t.Fatalf("expected TCP listener on port %d to be closed after Shutdown", port)
	}

	// Verify RestartListening flow still works after a completed Shutdown.
	if err := srv.StartListening(); err != nil {
		t.Fatalf("second StartListening failed: %v", err)
	}
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown failed: %v", err)
	}
}

func TestOverviewLiveHealthAndCustomSkinsUpdate(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}})

	// 1. /api/health reports SekaiLab MC
	reqH := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqH.RemoteAddr = "127.0.0.1:54321"
	recH := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recH, reqH)
	if recH.Code != http.StatusOK {
		t.Fatalf("health HTTP %d", recH.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(recH.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["app"] != "SekaiLab MC" {
		t.Fatalf("expected app=SekaiLab MC, got %v", health["app"])
	}

	// 2. Create BDS server -> default allowCustomSkins = true -> PUT false & verify persisted
	created, err := mgr.CreateServer(models.ServerInstance{
		Name:         "BDS Skin Test",
		Engine:       models.EngineBDS,
		MCVersion:    "latest",
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created.CustomSkinsAllowed() {
		t.Fatal("expected CustomSkinsAllowed() default true")
	}

	updBody := []byte(`{"allowCustomSkins":false}`)
	reqUpd := httptest.NewRequest(http.MethodPut, "/api/servers/"+created.ID, bytes.NewReader(updBody))
	reqUpd.RemoteAddr = "127.0.0.1:54321"
	recUpd := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recUpd, reqUpd)
	if recUpd.Code != http.StatusOK {
		t.Fatalf("update HTTP %d: %s", recUpd.Code, recUpd.Body.String())
	}
	var updated models.ServerInstance
	if err := json.Unmarshal(recUpd.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.CustomSkinsAllowed() {
		t.Fatal("expected CustomSkinsAllowed() to be false after PUT update")
	}

	// 3. /api/overview/live returns all expected sections
	reqLive := httptest.NewRequest(http.MethodGet, "/api/overview/live", nil)
	reqLive.RemoteAddr = "127.0.0.1:54321"
	recLive := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recLive, reqLive)
	if recLive.Code != http.StatusOK {
		t.Fatalf("overview/live HTTP %d", recLive.Code)
	}
	var live map[string]any
	if err := json.Unmarshal(recLive.Body.Bytes(), &live); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"servers", "playit", "portwarp", "bore", "e4mc", "pinggy", "p2p"} {
		if _, ok := live[key]; !ok {
			t.Fatalf("missing key %q in /api/overview/live response", key)
		}
	}
}

func TestCreateServerWorldSeedAndGzipMiddleware(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	staticFS := fstest.MapFS{
		"index.html":            {Data: []byte("<html>ok</html>")},
		"assets/app-abc123.js": {Data: []byte("console.log('sekailab');")},
	}
	srv := NewServer(store, mgr, playit, staticFS)

	// 1. POST /api/servers persists worldSeed
	payload := []byte(`{"name":"Cherry SMP","engine":"paper","mcVersion":"1.21.4","worldSeed":"  4167799982467607063  ","eulaAccepted":true}`)
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/servers", bytes.NewReader(payload))
	reqCreate.RemoteAddr = "127.0.0.1:54321"
	recCreate := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 create, got %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created models.ServerInstance
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.WorldSeed != "4167799982467607063" {
		t.Fatalf("expected trimmed worldSeed persisted, got %q", created.WorldSeed)
	}

	// 2. GET /api/overview/live with Accept-Encoding: gzip compresses cleanly
	reqGz := httptest.NewRequest(http.MethodGet, "/api/overview/live", nil)
	reqGz.RemoteAddr = "127.0.0.1:54321"
	reqGz.Header.Set("Accept-Encoding", "gzip, deflate")
	recGz := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recGz, reqGz)
	if recGz.Code != http.StatusOK {
		t.Fatalf("expected 200 overview/live gzip, got %d", recGz.Code)
	}
	if gotEnc := recGz.Header().Get("Content-Encoding"); gotEnc != "gzip" {
		t.Fatalf("expected Content-Encoding: gzip, got %q", gotEnc)
	}
	gr, err := gzip.NewReader(recGz.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader failed: %v", err)
	}
	unzipped, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("gzip ReadAll failed: %v", err)
	}
	var live map[string]any
	if err := json.Unmarshal(unzipped, &live); err != nil {
		t.Fatalf("unmarshaling gzipped overview failed: %v", err)
	}
	if _, ok := live["servers"]; !ok {
		t.Fatalf("expected servers in gzipped payload, got %v", live)
	}

	// 3. Static asset under /assets/ gets immutable Cache-Control
	reqAsset := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	reqAsset.RemoteAddr = "127.0.0.1:54321"
	recAsset := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAsset, reqAsset)
	if recAsset.Code != http.StatusOK {
		t.Fatalf("expected 200 asset, got %d", recAsset.Code)
	}
	if cc := recAsset.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("expected immutable cache-control on hashed asset, got %q", cc)
	}
}

func TestAPIDepsStatusAndRefreshSystem(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}})

	reqDeps := httptest.NewRequest(http.MethodGet, "/api/system/deps/status", nil)
	reqDeps.RemoteAddr = "127.0.0.1:54321"
	recDeps := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDeps, reqDeps)
	if recDeps.Code != http.StatusOK {
		t.Fatalf("expected 200 deps status, got %d: %s", recDeps.Code, recDeps.Body.String())
	}
	var st models.DepsEnsureStatus
	if err := json.Unmarshal(recDeps.Body.Bytes(), &st); err != nil {
		t.Fatalf("invalid deps status JSON: %v", err)
	}
	if st.Stage != "ready" && st.Stage != "missing" {
		t.Fatalf("unexpected deps stage %q", st.Stage)
	}

	reqSys := httptest.NewRequest(http.MethodGet, "/api/system?refresh=true", nil)
	reqSys.RemoteAddr = "127.0.0.1:54321"
	recSys := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recSys, reqSys)
	if recSys.Code != http.StatusOK {
		t.Fatalf("expected 200 system?refresh=true, got %d", recSys.Code)
	}

	// Custom Skins endpoints across Paper/Fabric (skinsrestorer), BDS (bedrock_pack), and Vanilla (unsupported)
	paperInst, err := mgr.CreateServer(models.ServerInstance{
		Name:         "Skin Paper",
		Engine:       models.EnginePaper,
		MCVersion:    "1.21.4",
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	fabricInst, err := mgr.CreateServer(models.ServerInstance{
		Name:         "Skin Fabric",
		Engine:       models.EngineFabric,
		MCVersion:    "26.2",
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bdsInst, err := mgr.CreateServer(models.ServerInstance{
		Name:      "Skin BDS",
		Engine:    models.EngineBDS,
		MCVersion: "latest",
	})
	if err != nil {
		t.Fatal(err)
	}
	vanillaInst, err := mgr.CreateServer(models.ServerInstance{
		Name:         "Skin Vanilla",
		Engine:       models.EngineVanilla,
		MCVersion:    "1.21.4",
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	checkSkinMode := func(id string, wantSupported bool, wantMode string) models.CustomSkinsResponse {
		req := httptest.NewRequest(http.MethodGet, "/api/servers/"+id+"/skins", nil)
		req.RemoteAddr = "127.0.0.1:54321"
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 skins for %s, got %d: %s", id, rec.Code, rec.Body.String())
		}
		var out models.CustomSkinsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("invalid skins JSON: %v", err)
		}
		if out.Supported != wantSupported || out.Mode != wantMode {
			t.Fatalf("skins mode mismatch for %s: got supported=%v mode=%q, want supported=%v mode=%q", id, out.Supported, out.Mode, wantSupported, wantMode)
		}
		return out
	}

	checkSkinMode(paperInst.ID, true, "skinsrestorer")
	checkSkinMode(fabricInst.ID, true, "skinsrestorer")
	checkSkinMode(bdsInst.ID, true, "bedrock_pack")
	checkSkinMode(vanillaInst.ID, false, "unsupported")

	// Offline Paper player skin assignment persists in Assignments & queues for join
	applyReq := httptest.NewRequest(http.MethodPost, "/api/servers/"+paperInst.ID+"/skins/apply", bytes.NewBufferString(`{"skinName":"hero","playerName":"kurisu"}`))
	applyReq.RemoteAddr = "127.0.0.1:54321"
	applyReq.Header.Set("Content-Type", "application/json")
	applyRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(applyRec, applyReq)
	if applyRec.Code != http.StatusOK {
		t.Fatalf("expected 200 offline apply, got %d: %s", applyRec.Code, applyRec.Body.String())
	}
	var applyOut map[string]any
	_ = json.Unmarshal(applyRec.Body.Bytes(), &applyOut)
	if applyOut["queuedForJoin"] != true {
		t.Fatalf("expected queuedForJoin=true when server offline, got %v", applyOut)
	}
	paperSkinsAfter := checkSkinMode(paperInst.ID, true, "skinsrestorer")
	if paperSkinsAfter.Assignments["kurisu"] != "hero" {
		t.Fatalf("expected persisted assignment kurisu=hero, got %+v", paperSkinsAfter.Assignments)
	}

	// BDS PNG upload -> image preview -> .mcpack export
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 128, A: 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	var mpBody bytes.Buffer
	mw := multipart.NewWriter(&mpBody)
	fw, _ := mw.CreateFormFile("file", "rimuru.png")
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mw.WriteField("variant", "slim")
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/servers/"+bdsInst.ID+"/skins/upload-png", &mpBody)
	upReq.RemoteAddr = "127.0.0.1:54321"
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 BDS PNG upload, got %d: %s", upRec.Code, upRec.Body.String())
	}

	imgReq := httptest.NewRequest(http.MethodGet, "/api/servers/"+bdsInst.ID+"/skins/rimuru/image", nil)
	imgReq.RemoteAddr = "127.0.0.1:54321"
	imgRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(imgRec, imgReq)
	if imgRec.Code != http.StatusOK || imgRec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 image/png, got %d ct=%q", imgRec.Code, imgRec.Header().Get("Content-Type"))
	}

	packReq := httptest.NewRequest(http.MethodGet, "/api/servers/"+bdsInst.ID+"/skins/export-mcpack", nil)
	packReq.RemoteAddr = "127.0.0.1:54321"
	packRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(packRec, packReq)
	if packRec.Code != http.StatusOK {
		t.Fatalf("expected 200 .mcpack export, got %d: %s", packRec.Code, packRec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(packRec.Body.Bytes()), int64(packRec.Body.Len()))
	if err != nil || len(zr.File) < 4 {
		t.Fatalf("expected valid .mcpack zip, err=%v files=%d", err, len(zr.File))
	}
}

func TestAPIWorldlinesAndEcoConfig(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	// Create test server and seed world files
	inst, err := mgr.CreateServer(models.ServerInstance{
		Name:         "Worldline Lab",
		Engine:       models.EnginePaper,
		MCVersion:    "1.21.4",
		MemoryMB:     2048,
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	worldDir := filepath.Join(inst.Path, inst.ActiveWorld)
	_ = os.MkdirAll(worldDir, 0o755)
	_ = os.WriteFile(filepath.Join(worldDir, "level.dat"), []byte("root-world-data"), 0o644)

	doReq := func(method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		req.RemoteAddr = "127.0.0.1:54321"
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. Update Eco & ChatCommands settings (clamping bounds)
	updPayload := `{"eco":{"enabled":true,"mode":"light","idleMinutes":999,"idleTickRate":1,"sleepMotd":"  Sleeping Now "},"chatCommands":{"enabled":true,"requireOp":true,"allowedPlayers":["mkkurisu","  Player2  "]}}`
	recUpd := doReq(http.MethodPut, "/api/servers/"+inst.ID, bytes.NewBufferString(updPayload), "application/json")
	if recUpd.Code != http.StatusOK {
		t.Fatalf("expected 200 update server, got %d: %s", recUpd.Code, recUpd.Body.String())
	}
	var updatedInst models.ServerInstance
	_ = json.Unmarshal(recUpd.Body.Bytes(), &updatedInst)
	if !updatedInst.Eco.Enabled || updatedInst.Eco.IdleMinutes != 240 || updatedInst.Eco.IdleTickRate != 2 || updatedInst.Eco.SleepMOTD != "Sleeping Now" {
		t.Fatalf("unexpected clamped Eco config: %+v", updatedInst.Eco)
	}
	if updatedInst.ChatCommands == nil || len(updatedInst.ChatCommands.AllowedPlayers) != 2 {
		t.Fatalf("unexpected ChatCommands config: %+v", updatedInst.ChatCommands)
	}

	// 2. GET /worldlines auto-bootstraps root node
	recGet := doReq(http.MethodGet, "/api/servers/"+inst.ID+"/worldlines", nil, "")
	if recGet.Code != http.StatusOK {
		t.Fatalf("expected 200 get worldlines, got %d: %s", recGet.Code, recGet.Body.String())
	}
	var g0 models.WorldlineGraph
	if err := json.Unmarshal(recGet.Body.Bytes(), &g0); err != nil {
		t.Fatal(err)
	}
	if g0.ActiveNodeID != "wl-root" || len(g0.Nodes) != 1 || g0.Nodes[0].Divergence != "1.048596" {
		t.Fatalf("unexpected bootstrapped graph: %+v", g0)
	}

	// 3. POST /worldlines creates a branch
	recBranch := doReq(http.MethodPost, "/api/servers/"+inst.ID+"/worldlines", bytes.NewBufferString(`{"name":"TNT Experiment","note":"Dangerous test","accentColor":"rose"}`), "application/json")
	if recBranch.Code != http.StatusCreated {
		t.Fatalf("expected 201 create worldline, got %d: %s", recBranch.Code, recBranch.Body.String())
	}
	var createResp struct {
		Graph models.WorldlineGraph `json:"graph"`
		Node  models.WorldlineNode  `json:"node"`
	}
	_ = json.Unmarshal(recBranch.Body.Bytes(), &createResp)
	branchID := createResp.Node.ID
	if branchID == "" || createResp.Graph.ActiveNodeID != branchID {
		t.Fatalf("expected new active branch, got %+v", createResp)
	}

	// 4. PUT /worldlines/layout updates (x, y) coordinates
	layoutPayload := fmt.Sprintf(`{"points":[{"id":"%s","x":512.5,"y":275}]}`, branchID)
	recLayout := doReq(http.MethodPut, "/api/servers/"+inst.ID+"/worldlines/layout", bytes.NewBufferString(layoutPayload), "application/json")
	if recLayout.Code != http.StatusOK {
		t.Fatalf("expected 200 layout update, got %d: %s", recLayout.Code, recLayout.Body.String())
	}

	// 5. PUT /worldlines/{nodeId} renames node
	recRename := doReq(http.MethodPut, "/api/servers/"+inst.ID+"/worldlines/"+branchID, bytes.NewBufferString(`{"name":"Beta Branch"}`), "application/json")
	if recRename.Code != http.StatusOK {
		t.Fatalf("expected 200 rename node, got %d: %s", recRename.Code, recRename.Body.String())
	}

	// 6. Upload custom PNG thumbnail & fetch it raw (un-gzipped)
	img := image.NewRGBA(image.Rect(0, 0, 128, 72))
	img.SetRGBA(0, 0, color.RGBA{16, 185, 129, 255})
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "snap.png")
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mw.Close()

	recThumbUp := doReq(http.MethodPost, "/api/servers/"+inst.ID+"/worldlines/"+branchID+"/thumbnail", &mp, mw.FormDataContentType())
	if recThumbUp.Code != http.StatusOK {
		t.Fatalf("expected 200 thumb upload, got %d: %s", recThumbUp.Code, recThumbUp.Body.String())
	}
	recThumbGet := doReq(http.MethodGet, "/api/servers/"+inst.ID+"/worldlines/"+branchID+"/thumbnail", nil, "")
	if recThumbGet.Code != http.StatusOK || recThumbGet.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 image/png thumb, got %d ct=%q", recThumbGet.Code, recThumbGet.Header().Get("Content-Type"))
	}

	// 7. Mutate world, switch back to wl-root, then delete branch
	_ = os.WriteFile(filepath.Join(worldDir, "level.dat"), []byte("tnt-crater"), 0o644)
	recSwitch := doReq(http.MethodPost, "/api/servers/"+inst.ID+"/worldlines/wl-root/switch", bytes.NewBufferString(`{"autoSaveCurrent":true}`), "application/json")
	if recSwitch.Code != http.StatusOK {
		t.Fatalf("expected 200 switch back to root, got %d: %s", recSwitch.Code, recSwitch.Body.String())
	}
	restoredData, _ := os.ReadFile(filepath.Join(worldDir, "level.dat"))
	if string(restoredData) != "root-world-data" {
		t.Fatalf("expected rewound world data, got %q", string(restoredData))
	}

	recDelNode := doReq(http.MethodDelete, "/api/servers/"+inst.ID+"/worldlines/"+branchID, nil, "")
	if recDelNode.Code != http.StatusOK {
		t.Fatalf("expected 200 delete non-active branch, got %d: %s", recDelNode.Code, recDelNode.Body.String())
	}

	// 8. Test Sleep mode endpoint on allocated free port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	_ = doReq(http.MethodPut, "/api/servers/"+inst.ID, bytes.NewBufferString(fmt.Sprintf(`{"javaPort":%d}`, freePort)), "application/json")
	recSleep := doReq(http.MethodPost, "/api/servers/"+inst.ID+"/sleep", nil, "")
	if recSleep.Code != http.StatusOK {
		t.Fatalf("expected 200 sleep mode, got %d: %s", recSleep.Code, recSleep.Body.String())
	}
	var sleepingInst models.ServerInstance
	_ = json.Unmarshal(recSleep.Body.Bytes(), &sleepingInst)
	if sleepingInst.Status != models.StatusSleeping {
		t.Fatalf("expected status sleeping, got %q", sleepingInst.Status)
	}
	_ = mgr.Stop(inst.ID)
}

func TestConfigNicknamePersistence(t *testing.T) {
	t.Setenv("SEKAILAB_ARCHIVE_DIR", t.TempDir())
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := NewServer(store, mgr, playit, fstest.MapFS{"index.html": {Data: []byte("<html>ok</html>")}})

	req := httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewBufferString(`{"nickname":"Lab Member #004","nicknamePrompted":true}`))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config failed: %d %s", rec.Code, rec.Body.String())
	}
	var cfg models.AppConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Nickname != "Lab Member #004" || !cfg.NicknamePrompted {
		t.Fatalf("unexpected nickname config: %+v", cfg)
	}

	// Re-open store from same DataDir to verify atomic persistence
	reloaded, err := storage.NewStore(store.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	rcfg := reloaded.GetConfig()
	if rcfg.Nickname != "Lab Member #004" || !rcfg.NicknamePrompted {
		t.Fatalf("nickname did not persist across store reload: %+v", rcfg)
	}
}
