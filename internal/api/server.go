package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/addons"
	"github.com/mkkurisu/sekailab-mc/internal/config"
	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/network"
	"github.com/mkkurisu/sekailab-mc/internal/portable"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
	"github.com/mkkurisu/sekailab-mc/internal/worlds"
	"github.com/gorilla/websocket"
)

type cachedVersionList struct {
	versions  []string
	fetchedAt time.Time
}

type cachedSkinPreview struct {
	data      []byte
	createdAt time.Time
}

type Server struct {
	store    *storage.Store
	manager  *engine.Manager
	playit   *network.PlayitManager
	portwarp *network.PortwarpManager
	bore     *network.BoreManager
	e4mc     *network.E4mcManager
	pinggy   *network.PinggyManager
	p2p      *network.P2PManager
	iroh     *network.IrohManager
	byovps   *network.VPSBridgeManager
	portable *portable.Manager
	staticFS fs.FS

	upgrader websocket.Upgrader
	handler  http.Handler

	srvMu      sync.Mutex
	httpServer *http.Server
	actualAddr string
	shutdownCh chan struct{}

	javaCacheMu     sync.Mutex
	cachedJava      engine.JavaInfo
	cachedJavaAt    time.Time
	depsMu           sync.Mutex
	depsState        models.DepsEnsureStatus
	versionsCacheMu  sync.Mutex
	versionsCache    map[models.EngineType]cachedVersionList
	skinPreviewMu    sync.Mutex
	skinPreviewCache map[string]cachedSkinPreview
}

func NewServer(store *storage.Store, manager *engine.Manager, playit *network.PlayitManager, staticFS fs.FS) *Server {
	s := &Server{
		store:            store,
		manager:          manager,
		playit:           playit,
		portwarp:         network.NewPortwarpManager(store.DataDir(), store.BinDir()),
		bore:             network.NewBoreManager(),
		e4mc:             network.NewE4mcManager(),
		pinggy:           network.NewPinggyManager(),
		p2p:              network.NewP2PManager(),
		iroh:             network.NewIrohManager(store.BinDir()),
		byovps:           network.NewVPSBridgeManager(),
		portable:         portable.NewManager(store),
		staticFS:         staticFS,
		shutdownCh:       make(chan struct{}),
		versionsCache:    make(map[models.EngineType]cachedVersionList),
		skinPreviewCache: make(map[string]cachedSkinPreview),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     func(_ *http.Request) bool { return true },
		},
	}
	if manager != nil {
		manager.SetAutoBackupFunc(worlds.CreateAutoBackup)
		manager.SetWorldlineSnapshotFunc(worlds.CreateWorldlineFromLive)
		manager.SetOnServerStopped(worlds.SyncActiveWorldlineAfterStop)
		manager.SetOnPlayerJoin(func(inst models.ServerInstance, playerName string) {
			if !inst.CustomSkinsAllowed() || addons.SkinModeForEngine(inst.Engine) != "skinsrestorer" {
				return
			}
			assigned := addons.LookupAssignedSkin(inst.Path, playerName)
			if assigned == "" {
				return
			}
			// Wait briefly for player login / Geyser Floodgate UUID sync, then always re-issue
			// live `skin set` when SkinsRestorer is present so stale cache doesn't drop the skin.
			time.Sleep(2 * time.Second)
			if !manager.IsRunning(inst.ID) {
				return
			}
			_ = addons.SavePlayerSkinAssignment(inst, playerName, assigned)
			if addons.HasSkinsRestorerPlugin(inst) {
				_ = manager.SendCommand(inst.ID, fmt.Sprintf("skin set %s %s", assigned, playerName))
			}
		})
		manager.SetOnPlayerReskin(func(inst models.ServerInstance, playerName string) (string, error) {
			if addons.SkinModeForEngine(inst.Engine) != "skinsrestorer" {
				return "", engine.ErrReskinUnsupported
			}
			if !addons.HasSkinsRestorerPlugin(inst) {
				return "", engine.ErrSkinsRestorerMissing
			}
			assigned := addons.LookupAssignedSkin(inst.Path, playerName)
			if assigned == "" {
				return "", engine.ErrNoAssignedSkin
			}
			_ = addons.SavePlayerSkinAssignment(inst, playerName, assigned)
			if err := manager.SendCommand(inst.ID, fmt.Sprintf("skin set %s %s", assigned, playerName)); err != nil {
				return "", err
			}
			return assigned, nil
		})
	}
	if store != nil {
		syncPackagesLanguage(store.GetConfig().Language)
	}
	s.handler = s.withMiddleware(s.routes())
	return s
}

func syncPackagesLanguage(lang string) {
	engine.SetLanguage(lang)
	addons.SetLanguage(lang)
	network.SetLanguage(lang)
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) ActualURL() string {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	if s.actualAddr == "" {
		cfg := s.store.GetConfig()
		return fmt.Sprintf("http://127.0.0.1:%d", cfg.APIPort)
	}
	_, port, err := net.SplitHostPort(s.actualAddr)
	if err != nil {
		return "http://" + s.actualAddr
	}
	return "http://127.0.0.1:" + port
}

func (s *Server) StartListening() error {
	cfg := s.store.GetConfig()
	bindHost := cfg.BindAddress
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}
	port := cfg.APIPort
	if port <= 0 {
		port = 25580
	}
	addr := fmt.Sprintf("%s:%d", bindHost, port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	s.srvMu.Lock()
	s.httpServer = srv
	s.actualAddr = ln.Addr().String()
	if s.shutdownCh == nil {
		s.shutdownCh = make(chan struct{})
	}
	s.srvMu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func (s *Server) getShutdownCh() <-chan struct{} {
	s.srvMu.Lock()
	defer s.srvMu.Unlock()
	if s.shutdownCh == nil {
		s.shutdownCh = make(chan struct{})
	}
	return s.shutdownCh
}

func (s *Server) closeShutdownCh() {
	s.srvMu.Lock()
	if s.shutdownCh != nil {
		close(s.shutdownCh)
		s.shutdownCh = nil
	}
	s.srvMu.Unlock()
}

func (s *Server) RestartListening() error {
	_ = s.Shutdown(context.Background())
	return s.StartListening()
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.closeShutdownCh()

	var wg sync.WaitGroup
	stopMgr := func(fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = fn()
		}()
	}
	if s.p2p != nil {
		stopMgr(s.p2p.Stop)
	}
	if s.iroh != nil {
		stopMgr(s.iroh.Stop)
	}
	if s.byovps != nil {
		stopMgr(s.byovps.Stop)
	}
	if s.e4mc != nil {
		stopMgr(s.e4mc.Stop)
	}
	if s.pinggy != nil {
		stopMgr(s.pinggy.Stop)
	}
	if s.bore != nil {
		stopMgr(s.bore.Stop)
	}
	if s.portwarp != nil {
		stopMgr(s.portwarp.Stop)
	}
	wg.Wait()

	s.srvMu.Lock()
	srv := s.httpServer
	s.httpServer = nil
	s.srvMu.Unlock()
	if srv != nil {
		cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		err := srv.Shutdown(cctx)
		_ = srv.Close()
		if err == context.DeadlineExceeded || err == context.Canceled || err == http.ErrServerClosed {
			return nil
		}
		return err
	}
	return nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// Health & System & Live Overview
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/system", s.handleSystem)
	mux.HandleFunc("GET /api/overview/live", s.handleOverviewLive)
	mux.HandleFunc("POST /api/system/install-java", s.handleInstallJava)
	mux.HandleFunc("GET /api/system/deps/status", s.handleDepsStatus)
	mux.HandleFunc("POST /api/system/deps/ensure", s.handleDepsEnsure)

	// App Config & Pairing
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handleUpdateConfig)
	mux.HandleFunc("POST /api/config/regenerate-token", s.handleRegenerateToken)

	// Catalog
	mux.HandleFunc("GET /api/catalog/engines", s.handleCatalogEngines)
	mux.HandleFunc("GET /api/catalog/versions/{engine}", s.handleCatalogVersions)

	// Servers CRUD & Lifecycle
	mux.HandleFunc("GET /api/servers", s.handleListServers)
	mux.HandleFunc("POST /api/servers", s.handleCreateServer)
	mux.HandleFunc("GET /api/servers/{id}", s.handleGetServer)
	mux.HandleFunc("PUT /api/servers/{id}", s.handleUpdateServer)
	mux.HandleFunc("DELETE /api/servers/{id}", s.handleDeleteServer)
	mux.HandleFunc("POST /api/servers/{id}/install", s.handleInstallServer)
	mux.HandleFunc("POST /api/servers/{id}/start", s.handleStartServer)
	mux.HandleFunc("POST /api/servers/{id}/stop", s.handleStopServer)
	mux.HandleFunc("POST /api/servers/{id}/sleep", s.handleSleepServer)
	mux.HandleFunc("POST /api/servers/{id}/restart", s.handleRestartServer)
	mux.HandleFunc("POST /api/servers/{id}/command", s.handleSendCommand)
	mux.HandleFunc("GET /api/servers/{id}/metrics", s.handleGetMetrics)
	mux.HandleFunc("GET /api/servers/{id}/players", s.handleGetPlayers)
	mux.HandleFunc("GET /api/servers/{id}/properties", s.handleGetProperties)
	mux.HandleFunc("PUT /api/servers/{id}/properties", s.handleUpdateProperties)
	mux.HandleFunc("POST /api/servers/{id}/optimize-lag", s.handleOptimizeServerLag)
	mux.HandleFunc("POST /api/servers/{id}/update-packages", s.handleUpdateServerPackages)

	// Multi-Store (Modrinth, Hangar, SpigotMC, CurseForge, URL) & Addons
	mux.HandleFunc("GET /api/modrinth/search", s.handleModrinthSearch)
	mux.HandleFunc("GET /api/addons/search", s.handleSearchAddons)
	mux.HandleFunc("GET /api/modrinth/project/{projectId}/versions", s.handleModrinthVersions)
	mux.HandleFunc("POST /api/servers/{id}/addons/install-modrinth", s.handleInstallModrinth)
	mux.HandleFunc("POST /api/servers/{id}/addons/install-store", s.handleInstallStoreAddon)
	mux.HandleFunc("GET /api/servers/{id}/addons", s.handleListAddons)
	mux.HandleFunc("POST /api/servers/{id}/addons/upload", s.handleUploadAddon)
	mux.HandleFunc("POST /api/servers/{id}/addons/toggle", s.handleToggleAddon)
	mux.HandleFunc("DELETE /api/servers/{id}/addons", s.handleDeleteAddon)

	// Packs, Custom Skins & Shaders
	mux.HandleFunc("GET /api/servers/{id}/packs", s.handleListPacks)
	mux.HandleFunc("POST /api/servers/{id}/packs/upload", s.handleUploadPack)
	mux.HandleFunc("POST /api/servers/{id}/packs/apply", s.handleApplyPack)
	mux.HandleFunc("GET /api/servers/{id}/packs/export-mrpack", s.handleExportMRPack)
	mux.HandleFunc("GET /packs/{id}/{filename}", s.handleServePackFile)
	mux.HandleFunc("GET /api/servers/{id}/skins", s.handleListCustomSkins)
	mux.HandleFunc("GET /api/skins/gallery", s.handleSearchOnlineSkins)
	mux.HandleFunc("GET /api/skins/preview", s.handleRenderOnlineSkinPreview)
	mux.HandleFunc("GET /api/skins/download", s.handleDownloadOnlineSkin)
	mux.HandleFunc("POST /api/servers/{id}/skins/upload-png", s.handleUploadCustomPNGSkin)
	mux.HandleFunc("POST /api/servers/{id}/skins/import-online", s.handleImportOnlineSkin)
	mux.HandleFunc("POST /api/servers/{id}/skins/apply", s.handleApplyCustomSkin)
	mux.HandleFunc("POST /api/servers/{id}/skins/install-plugin", s.handleInstallSkinsPlugin)
	mux.HandleFunc("GET /api/servers/{id}/skins/export-mcpack", s.handleExportBedrockSkinPack)
	mux.HandleFunc("GET /api/servers/{id}/skins/{name}/image", s.handleServeCustomSkinImage)
	mux.HandleFunc("DELETE /api/servers/{id}/skins/{name}", s.handleDeleteCustomSkin)

	// Worlds, Backups & Worldlines
	mux.HandleFunc("GET /api/servers/{id}/worlds", s.handleListWorlds)
	mux.HandleFunc("POST /api/servers/{id}/worlds/import", s.handleImportWorld)
	mux.HandleFunc("POST /api/servers/{id}/worlds/switch", s.handleSwitchWorld)
	mux.HandleFunc("GET /api/servers/{id}/worlds/{name}/export", s.handleExportWorld)
	mux.HandleFunc("DELETE /api/servers/{id}/worlds/{name}", s.handleDeleteWorld)
	mux.HandleFunc("GET /api/servers/{id}/backups", s.handleListBackups)
	mux.HandleFunc("POST /api/servers/{id}/backups", s.handleCreateBackup)
	mux.HandleFunc("POST /api/servers/{id}/backups/live", s.handleTriggerLiveBackup)
	mux.HandleFunc("POST /api/servers/{id}/backups/{filename}/restore", s.handleRestoreBackup)
	mux.HandleFunc("DELETE /api/servers/{id}/backups/{filename}", s.handleDeleteBackup)
	mux.HandleFunc("GET /api/servers/{id}/worldlines", s.handleGetWorldlines)
	mux.HandleFunc("POST /api/servers/{id}/worldlines", s.handleCreateWorldline)
	mux.HandleFunc("PUT /api/servers/{id}/worldlines/layout", s.handleUpdateWorldlineLayout)
	mux.HandleFunc("PUT /api/servers/{id}/worldlines/{nodeId}", s.handleUpdateWorldlineNode)
	mux.HandleFunc("POST /api/servers/{id}/worldlines/{nodeId}/switch", s.handleSwitchWorldline)
	mux.HandleFunc("GET /api/servers/{id}/worldlines/{nodeId}/thumbnail", s.handleServeWorldlineThumbnail)
	mux.HandleFunc("POST /api/servers/{id}/worldlines/{nodeId}/thumbnail", s.handleUploadWorldlineThumbnail)
	mux.HandleFunc("DELETE /api/servers/{id}/worldlines/{nodeId}", s.handleDeleteWorldlineNode)

	// Network, UPnP, Direct P2P, e4mc, pinggy.io, bore.pub & playit.gg
	mux.HandleFunc("GET /api/network/diagnostics", s.handleNetworkDiagnostics)
	mux.HandleFunc("POST /api/network/upnp/map", s.handleUPnPMap)
	mux.HandleFunc("POST /api/network/upnp/unmap", s.handleUPnPUnmap)
	mux.HandleFunc("GET /api/network/p2p/status", s.handleP2PStatus)
	mux.HandleFunc("POST /api/network/p2p/host", s.handleP2PHost)
	mux.HandleFunc("POST /api/network/p2p/join", s.handleP2PJoin)
	mux.HandleFunc("POST /api/network/p2p/stop", s.handleP2PStop)
	mux.HandleFunc("GET /api/network/playit/status", s.handlePlayitStatus)
	mux.HandleFunc("POST /api/network/playit/install", s.handlePlayitInstall)
	mux.HandleFunc("POST /api/network/playit/start", s.handlePlayitStart)
	mux.HandleFunc("POST /api/network/playit/stop", s.handlePlayitStop)
	mux.HandleFunc("POST /api/network/playit/reset", s.handlePlayitReset)
	mux.HandleFunc("POST /api/network/playit/setup", s.handlePlayitSetup)
	mux.HandleFunc("GET /api/network/portwarp/status", s.handlePortwarpStatus)
	mux.HandleFunc("POST /api/network/portwarp/install", s.handlePortwarpInstall)
	mux.HandleFunc("POST /api/network/portwarp/login", s.handlePortwarpLogin)
	mux.HandleFunc("POST /api/network/portwarp/logout", s.handlePortwarpLogout)
	mux.HandleFunc("POST /api/network/portwarp/start", s.handlePortwarpStart)
	mux.HandleFunc("POST /api/network/portwarp/stop", s.handlePortwarpStop)
	mux.HandleFunc("GET /api/network/e4mc/status", s.handleE4mcStatus)
	mux.HandleFunc("POST /api/network/e4mc/start", s.handleE4mcStart)
	mux.HandleFunc("POST /api/network/e4mc/stop", s.handleE4mcStop)
	mux.HandleFunc("GET /api/network/pinggy/status", s.handlePinggyStatus)
	mux.HandleFunc("POST /api/network/pinggy/start", s.handlePinggyStart)
	mux.HandleFunc("POST /api/network/pinggy/stop", s.handlePinggyStop)
	mux.HandleFunc("GET /api/network/bore/status", s.handleBoreStatus)
	mux.HandleFunc("POST /api/network/bore/start", s.handleBoreStart)
	mux.HandleFunc("POST /api/network/bore/stop", s.handleBoreStop)
	mux.HandleFunc("GET /api/network/iroh/status", s.handleIrohStatus)
	mux.HandleFunc("POST /api/network/iroh/install", s.handleIrohInstall)
	mux.HandleFunc("POST /api/network/iroh/host", s.handleIrohHost)
	mux.HandleFunc("POST /api/network/iroh/join", s.handleIrohJoin)
	mux.HandleFunc("POST /api/network/iroh/stop", s.handleIrohStop)
	mux.HandleFunc("GET /api/network/byovps/status", s.handleBYOVPSStatus)
	mux.HandleFunc("POST /api/network/byovps/start", s.handleBYOVPSStart)
	mux.HandleFunc("POST /api/network/byovps/stop", s.handleBYOVPSStop)
	mux.HandleFunc("POST /api/network/tunnel/auto-start", s.handleAutoStartTunnel)

	// Portable Packages (.slsf / .slwp / .sltp) & OS Archive Folders
	mux.HandleFunc("GET /api/archive/info", s.handleArchiveInfo)
	mux.HandleFunc("POST /api/archive/open", s.handleOpenArchive)
	mux.HandleFunc("POST /api/servers/{id}/packages/export", s.handleExportPackage)
	mux.HandleFunc("POST /api/packages/import", s.handleImportPackage)
	mux.HandleFunc("GET /api/packages/jobs/{jobId}", s.handleGetPackageJob)
	mux.HandleFunc("GET /api/packages/jobs/{jobId}/download", s.handleDownloadPackageJob)

	// WebSocket Console
	mux.HandleFunc("GET /api/ws/console/{id}", s.handleWSConsole)

	// SPA Static Files
	mux.Handle("/", s.spaHandler())
	return mux
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz            *gzip.Writer
	headerWritten bool
	gzipActive    bool
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.headerWritten {
		return
	}
	g.headerWritten = true
	if code == http.StatusNoContent || code == http.StatusNotModified || code < 200 {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	g.gzipActive = true
	h := g.ResponseWriter.Header()
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.headerWritten {
		g.WriteHeader(http.StatusOK)
	}
	if !g.gzipActive {
		return g.ResponseWriter.Write(b)
	}
	return g.gz.Write(b)
}

func (g *gzipResponseWriter) Flush() {
	if g.gzipActive && g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func shouldGzipRequest(r *http.Request) bool {
	if !strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		return false
	}
	if r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != "" || strings.HasPrefix(r.URL.Path, "/api/ws/") {
		return false
	}
	p := strings.ToLower(r.URL.Path)
	if strings.HasPrefix(p, "/packs/") || strings.HasPrefix(p, "/api/skins/preview") || strings.HasPrefix(p, "/api/skins/download") || strings.HasSuffix(p, "/image") || strings.HasSuffix(p, "/thumbnail") || strings.HasSuffix(p, "/export") || strings.HasSuffix(p, "/export-mrpack") || strings.HasSuffix(p, "/download") {
		return false
	}
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp", ".ico", ".zip", ".jar", ".mcpack", ".mcaddon", ".gz", ".woff2"} {
		if strings.HasSuffix(p, ext) {
			return false
		}
	}
	return true
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Sekai-Token")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Expose-Headers", "X-Sekai-Live-Applied")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Protect API endpoints when accessed from non-loopback hosts
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/health" {
			if !isLoopbackRequest(r) {
				expected := s.store.GetConfig().PairingToken
				provided := extractToken(r)
				if expected == "" || provided != expected {
					writeError(w, http.StatusUnauthorized, "yetkisiz erisim: gecerli eslestirme tokeni gerekli")
					return
				}
			}
		}

		if shouldGzipRequest(r) {
			gz := gzipWriterPool.Get().(*gzip.Writer)
			gz.Reset(w)
			grw := &gzipResponseWriter{ResponseWriter: w, gz: gz}
			defer func() {
				if grw.gzipActive {
					_ = gz.Close()
				}
				gz.Reset(io.Discard)
				gzipWriterPool.Put(gz)
			}()
			next.ServeHTTP(grw, r)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func isLoopbackRequest(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func extractToken(r *http.Request) string {
	if t := strings.TrimSpace(r.Header.Get("X-Sekai-Token")); t != "" {
		return t
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func (s *Server) spaHandler() http.Handler {
	if s.staticFS == nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(s.staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/packs/") {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+strings.TrimLeft(r.URL.Path, "/")), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if f, err := s.staticFS.Open(clean); err == nil {
			_ = f.Close()
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if clean == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=86400")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// Client-side route fallback
		raw, err := fs.ReadFile(s.staticFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(raw)
	})
}

// --- Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"app":     "SekaiLab MC",
		"version": "0.1.0",
		"time":    time.Now().UTC(),
	})
}

func (s *Server) invalidateJavaCache() {
	s.javaCacheMu.Lock()
	s.cachedJavaAt = time.Time{}
	s.javaCacheMu.Unlock()
}

func (s *Server) getJavaInfoCached(cfg models.AppConfig) engine.JavaInfo {
	s.javaCacheMu.Lock()
	if s.cachedJava.Detected && !s.cachedJavaAt.IsZero() && time.Since(s.cachedJavaAt) < 20*time.Second {
		info := s.cachedJava
		s.javaCacheMu.Unlock()
		return info
	}
	s.javaCacheMu.Unlock()

	info := engine.DetectJava(cfg.JavaPath, s.store.DataDir())
	s.javaCacheMu.Lock()
	s.cachedJava = info
	if info.Detected {
		s.cachedJavaAt = time.Now()
	} else {
		s.cachedJavaAt = time.Time{}
	}
	s.javaCacheMu.Unlock()
	return info
}

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "true" {
		s.invalidateJavaCache()
	}
	cfg := s.store.GetConfig()
	javaInfo := s.getJavaInfoCached(cfg)
	ov := engine.CollectSystemOverview(s.store.DataDir(), javaInfo)
	if cfg.SystemLanguage != "" {
		ov.SystemLanguage = cfg.SystemLanguage
	}
	if cfg.ArchiveDir != "" {
		ov.ArchiveDir = cfg.ArchiveDir
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleOverviewLive(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"servers":  s.store.ListInstances(),
		"playit":   s.playit.Status(),
		"portwarp": s.portwarp.Status(),
		"bore":     s.bore.Status(),
		"e4mc":     s.e4mc.Status(),
		"pinggy":   s.pinggy.Status(),
		"p2p":      s.p2p.Status(),
		"iroh":     s.iroh.Status(),
		"byovps":   s.byovps.Status(),
	})
}

func (s *Server) handleInstallJava(w http.ResponseWriter, r *http.Request) {
	major := 0
	if m, err := strconv.Atoi(r.URL.Query().Get("major")); err == nil && m >= 8 {
		major = m
	}
	info, err := engine.InstallManagedJRE(r.Context(), s.store.DataDir(), major, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.store.UpdateConfig(func(cfg *models.AppConfig) {
		cfg.JavaPath = info.Path
	})
	s.invalidateJavaCache()
	s.depsMu.Lock()
	s.depsState = models.DepsEnsureStatus{
		Done:         true,
		JavaDetected: true,
		JavaVersion:  info.Version,
		JavaMajor:    info.Major,
		TargetMajor:  info.Major,
		Stage:        "ready",
		Message:      fmt.Sprintf("Java %d hazir (%s)", info.Major, info.Version),
		Percent:      100,
	}
	s.depsMu.Unlock()
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDepsStatus(w http.ResponseWriter, r *http.Request) {
	s.depsMu.Lock()
	st := s.depsState
	s.depsMu.Unlock()

	if st.InProgress || st.Error != "" {
		writeJSON(w, http.StatusOK, st)
		return
	}

	s.invalidateJavaCache()
	cfg := s.store.GetConfig()
	info := s.getJavaInfoCached(cfg)
	stage := "missing"
	pct := 0
	if info.Detected {
		stage = "ready"
		pct = 100
	}
	msg := st.Message
	if info.Detected && msg == "" {
		msg = fmt.Sprintf("Java %d hazir (%s)", info.Major, info.Version)
	}
	writeJSON(w, http.StatusOK, models.DepsEnsureStatus{
		InProgress:   false,
		Done:         info.Detected,
		JavaDetected: info.Detected,
		JavaVersion:  info.Version,
		JavaMajor:    info.Major,
		Stage:        stage,
		Message:      msg,
		Percent:      pct,
	})
}

func (s *Server) handleDepsEnsure(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MinMajor    int  `json:"minMajor"`
		Force       bool `json:"force"`
		CheckUpdate bool `json:"checkUpdate"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}
	if body.MinMajor <= 0 {
		body.MinMajor = 21
	}

	if engine.DetectPlatformMode() == "android" {
		s.invalidateJavaCache()
		cfg := s.store.GetConfig()
		info := s.getJavaInfoCached(cfg)
		stage := "android-bridge"
		pct := 0
		if info.Detected {
			pct = 100
		}
		writeJSON(w, http.StatusOK, models.DepsEnsureStatus{
			Done:         info.Detected,
			JavaDetected: info.Detected,
			JavaVersion:  info.Version,
			JavaMajor:    info.Major,
			Stage:        stage,
			Percent:      pct,
		})
		return
	}

	s.depsMu.Lock()
	if s.depsState.InProgress {
		snap := s.depsState
		s.depsMu.Unlock()
		writeJSON(w, http.StatusAccepted, snap)
		return
	}
	s.invalidateJavaCache()
	cfg := s.store.GetConfig()
	current := s.getJavaInfoCached(cfg)

	if current.Detected && current.Major >= body.MinMajor && !body.Force && !body.CheckUpdate {
		snap := models.DepsEnsureStatus{
			Done:         true,
			JavaDetected: true,
			JavaVersion:  current.Version,
			JavaMajor:    current.Major,
			TargetMajor:  current.Major,
			Stage:        "ready",
			Message:      engine.Tr(fmt.Sprintf("Java %d hazır (%s)", current.Major, current.Version), fmt.Sprintf("Java %d ready (%s)", current.Major, current.Version)),
			Percent:      100,
		}
		s.depsState = snap
		s.depsMu.Unlock()
		writeJSON(w, http.StatusOK, snap)
		return
	}

	s.depsState = models.DepsEnsureStatus{
		InProgress:   true,
		Done:         false,
		JavaDetected: current.Detected,
		JavaVersion:  current.Version,
		JavaMajor:    current.Major,
		TargetMajor:  body.MinMajor,
		Stage:        "checking",
		Message:      engine.Tr("En güncel Java sürümü denetleniyor...", "Checking latest Java release..."),
		Percent:      5,
	}
	snap := s.depsState
	s.depsMu.Unlock()

	go func(cur engine.JavaInfo, minMajor int, force, checkUpdate bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()

		if !force && checkUpdate && cur.Detected && cur.Major >= minMajor {
			needsInstall, targetMajor, _ := engine.CheckManagedJREUpdate(ctx, s.store.DataDir(), cur, minMajor)
			if !needsInstall {
				s.depsMu.Lock()
				s.depsState = models.DepsEnsureStatus{
					InProgress:   false,
					Done:         true,
					JavaDetected: true,
					JavaVersion:  cur.Version,
					JavaMajor:    cur.Major,
					TargetMajor:  targetMajor,
					Stage:        "ready",
					Message:      engine.Tr(fmt.Sprintf("Java %d zaten en güncel sürümde (%s)", cur.Major, cur.Version), fmt.Sprintf("Java %d is already up to date (%s)", cur.Major, cur.Version)),
					Percent:      100,
				}
				s.depsMu.Unlock()
				return
			}
		}

		info, err := engine.InstallManagedJREWithProgress(ctx, s.store.DataDir(), minMajor, func(msg string, pct int) {
			stage := "downloading"
			if pct >= 80 && pct < 90 {
				stage = "extracting"
			} else if pct >= 90 {
				stage = "verifying"
			} else if pct < 10 {
				stage = "checking"
			}
			s.depsMu.Lock()
			s.depsState.Stage = stage
			s.depsState.Message = msg
			if pct >= 0 {
				s.depsState.Percent = pct
			}
			s.depsMu.Unlock()
		})

		if err != nil {
			s.depsMu.Lock()
			s.depsState.InProgress = false
			s.depsState.Done = true
			s.depsState.Stage = "error"
			s.depsState.Error = err.Error()
			s.depsState.Message = err.Error()
			s.depsMu.Unlock()
			return
		}

		_, _ = s.store.UpdateConfig(func(c *models.AppConfig) {
			c.JavaPath = info.Path
		})
		s.invalidateJavaCache()

		s.depsMu.Lock()
		s.depsState = models.DepsEnsureStatus{
			InProgress:   false,
			Done:         true,
			JavaDetected: true,
			JavaVersion:  info.Version,
			JavaMajor:    info.Major,
			TargetMajor:  info.Major,
			Stage:        "ready",
			Message:      engine.Tr(fmt.Sprintf("Java %d hazır (%s)", info.Major, info.Version), fmt.Sprintf("Java %d ready (%s)", info.Major, info.Version)),
			Percent:      100,
		}
		s.depsMu.Unlock()
	}(current, body.MinMajor, body.Force, body.CheckUpdate)

	writeJSON(w, http.StatusAccepted, snap)
}

func (s *Server) handleUpdateServerPackages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if s.manager.IsRunning(id) {
		writeError(w, http.StatusBadRequest, "sunucu calisirken paket guncellenemez, once durdurun")
		return
	}
	var messages []string
	updated, updErr := engine.RefreshManagedPackages(r.Context(), inst, true, func(msg string) {
		messages = append(messages, msg)
	})
	if updErr != nil && updated == 0 {
		writeError(w, http.StatusBadGateway, updErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updatedCount": updated,
		"messages":     messages,
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.GetConfig())
}

func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIPort                *int    `json:"apiPort"`
		RemoteEnabled          *bool   `json:"remoteEnabled"`
		Language               *string `json:"language"`
		JavaPath               *string `json:"javaPath"`
		PlayitAutoStart        *bool   `json:"playitAutoStart"`
		CurseForgeAPIKey       *string `json:"curseforgeApiKey"`
		P2PTurnEnabled         *bool   `json:"p2pTurnEnabled"`
		P2PTurnURL             *string `json:"p2pTurnUrl"`
		P2PTurnUser            *string `json:"p2pTurnUser"`
		P2PTurnPass            *string `json:"p2pTurnPass"`
		CloudflareTurnTokenID  *string `json:"cloudflareTurnTokenId"`
		CloudflareTurnAPIToken *string `json:"cloudflareTurnApiToken"`
		BYOVPSHost             *string `json:"byovpsHost"`
		BYOVPSPort             *int    `json:"byovpsPort"`
		BYOVPSSecret           *string `json:"byovpsSecret"`
		Nickname               *string `json:"nickname"`
		NicknamePrompted       *bool   `json:"nicknamePrompted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	prev := s.store.GetConfig()
	updated, err := s.store.UpdateConfig(func(cfg *models.AppConfig) {
		if body.APIPort != nil && *body.APIPort > 1024 && *body.APIPort <= 65535 {
			cfg.APIPort = *body.APIPort
		}
		if body.RemoteEnabled != nil {
			cfg.RemoteEnabled = *body.RemoteEnabled
		}
		if body.Language != nil && (*body.Language == "tr" || *body.Language == "en") {
			cfg.Language = *body.Language
			syncPackagesLanguage(cfg.Language)
		}
		if body.JavaPath != nil {
			cfg.JavaPath = strings.TrimSpace(*body.JavaPath)
		}
		if body.PlayitAutoStart != nil {
			cfg.PlayitAutoStart = *body.PlayitAutoStart
		}
		if body.CurseForgeAPIKey != nil {
			cfg.CurseForgeAPIKey = strings.TrimSpace(*body.CurseForgeAPIKey)
		}
		if body.P2PTurnEnabled != nil {
			v := *body.P2PTurnEnabled
			cfg.P2PTurnEnabled = &v
		}
		if body.P2PTurnURL != nil {
			cfg.P2PTurnURL = strings.TrimSpace(*body.P2PTurnURL)
		}
		if body.P2PTurnUser != nil {
			cfg.P2PTurnUser = strings.TrimSpace(*body.P2PTurnUser)
		}
		if body.P2PTurnPass != nil {
			cfg.P2PTurnPass = *body.P2PTurnPass
		}
		if body.CloudflareTurnTokenID != nil {
			cfg.CloudflareTurnTokenID = strings.TrimSpace(*body.CloudflareTurnTokenID)
		}
		if body.CloudflareTurnAPIToken != nil {
			cfg.CloudflareTurnAPIToken = strings.TrimSpace(*body.CloudflareTurnAPIToken)
		}
		if body.BYOVPSHost != nil {
			cfg.BYOVPSHost = strings.TrimSpace(*body.BYOVPSHost)
		}
		if body.BYOVPSPort != nil && *body.BYOVPSPort > 0 && *body.BYOVPSPort <= 65535 {
			cfg.BYOVPSPort = *body.BYOVPSPort
		}
		if body.BYOVPSSecret != nil {
			cfg.BYOVPSSecret = strings.TrimSpace(*body.BYOVPSSecret)
		}
		if body.Nickname != nil {
			nick := strings.TrimSpace(*body.Nickname)
			runes := []rune(nick)
			if len(runes) > 32 {
				nick = strings.TrimSpace(string(runes[:32]))
			}
			cfg.Nickname = nick
		}
		if body.NicknamePrompted != nil {
			cfg.NicknamePrompted = *body.NicknamePrompted
		}
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.JavaPath != nil {
		s.invalidateJavaCache()
	}
	if prev.BindAddress != updated.BindAddress || prev.APIPort != updated.APIPort {
		go func() {
			time.Sleep(150 * time.Millisecond)
			_ = s.RestartListening()
		}()
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRegenerateToken(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.RegenerateToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleCatalogEngines(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, engine.ListEngineDescriptors())
}

func (s *Server) handleCatalogVersions(w http.ResponseWriter, r *http.Request) {
	eng := models.EngineType(r.PathValue("engine"))
	s.versionsCacheMu.Lock()
	if entry, ok := s.versionsCache[eng]; ok && len(entry.versions) > 0 && time.Since(entry.fetchedAt) < 5*time.Minute {
		cached := make([]string, len(entry.versions))
		copy(cached, entry.versions)
		s.versionsCacheMu.Unlock()
		writeJSON(w, http.StatusOK, cached)
		return
	}
	s.versionsCacheMu.Unlock()

	versions, err := engine.FetchVersions(r.Context(), eng)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if len(versions) > 0 {
		s.versionsCacheMu.Lock()
		copied := make([]string, len(versions))
		copy(copied, versions)
		s.versionsCache[eng] = cachedVersionList{versions: copied, fetchedAt: time.Now()}
		s.versionsCacheMu.Unlock()
	}
	writeJSON(w, http.StatusOK, versions)
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.ListInstances())
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	var req models.ServerInstance
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	inst, err := s.manager.CreateServer(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, inst)
}

func (s *Server) handleGetServer(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Name             *string                    `json:"name"`
		MemoryMB         *int                       `json:"memoryMB"`
		JVMPreset        *models.JVMPreset          `json:"jvmPreset"`
		JavaPort         *int                       `json:"javaPort"`
		BedrockPort      *int                       `json:"bedrockPort"`
		AutoRestart      *bool                      `json:"autoRestart"`
		AutoBackup       *models.AutoBackupConfig   `json:"autoBackup"`
		ChatCommands     *models.ChatCommandsConfig `json:"chatCommands"`
		Eco              *models.EcoConfig          `json:"eco"`
		OfflineMode      *bool                      `json:"offlineMode"`
		AllowCustomSkins *bool                      `json:"allowCustomSkins"`
		EULAAccepted     *bool                      `json:"eulaAccepted"`
		JavaPath         *string                    `json:"javaPath"`
		CrossPlay        *models.CrossPlayConfig    `json:"crossPlay"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		inst.Name = strings.TrimSpace(*body.Name)
	}
	if body.MemoryMB != nil && *body.MemoryMB >= 512 {
		inst.MemoryMB = *body.MemoryMB
	}
	if body.JVMPreset != nil {
		inst.JVMPreset = *body.JVMPreset
	}
	if body.JavaPort != nil && *body.JavaPort > 0 {
		inst.JavaPort = *body.JavaPort
	}
	if body.BedrockPort != nil && *body.BedrockPort > 0 {
		inst.BedrockPort = *body.BedrockPort
	}
	if body.AutoRestart != nil {
		inst.AutoRestart = *body.AutoRestart
	}
	if body.AutoBackup != nil {
		ab := *body.AutoBackup
		if ab.IntervalMinutes < 5 {
			ab.IntervalMinutes = 5
		} else if ab.IntervalMinutes > 1440 {
			ab.IntervalMinutes = 1440
		}
		if ab.MaxKeep < 0 {
			ab.MaxKeep = 0
		}
		inst.AutoBackup = ab
	}
	if body.ChatCommands != nil {
		cc := *body.ChatCommands
		cleaned := make([]string, 0, len(cc.AllowedPlayers))
		for _, p := range cc.AllowedPlayers {
			if t := strings.TrimSpace(p); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		cc.AllowedPlayers = cleaned
		inst.ChatCommands = &cc
	}
	if body.Eco != nil {
		ec := *body.Eco
		mode := strings.ToLower(strings.TrimSpace(ec.Mode))
		if mode != "sleep" {
			mode = "light"
		}
		ec.Mode = mode
		if ec.IdleMinutes <= 0 {
			ec.IdleMinutes = 15
		} else if ec.IdleMinutes > 240 {
			ec.IdleMinutes = 240
		}
		if ec.IdleTickRate <= 0 {
			ec.IdleTickRate = 5
		} else if ec.IdleTickRate < 2 {
			ec.IdleTickRate = 2
		} else if ec.IdleTickRate > 10 {
			ec.IdleTickRate = 10
		}
		ec.SleepMOTD = strings.TrimSpace(ec.SleepMOTD)
		inst.Eco = ec
	}
	if body.OfflineMode != nil {
		inst.OfflineMode = *body.OfflineMode
	}
	if body.AllowCustomSkins != nil {
		v := *body.AllowCustomSkins
		inst.AllowCustomSkins = &v
	}
	if body.EULAAccepted != nil {
		inst.EULAAccepted = *body.EULAAccepted
	}
	if body.JavaPath != nil {
		inst.JavaPath = strings.TrimSpace(*body.JavaPath)
	}
	if body.CrossPlay != nil {
		inst.CrossPlay = *body.CrossPlay
	}
	if err := s.store.SaveInstance(inst); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.OfflineMode != nil || body.AllowCustomSkins != nil || body.CrossPlay != nil || body.ChatCommands != nil {
		_ = engine.SyncServerSettings(inst)
	}
	if body.AutoBackup != nil {
		s.manager.ReloadAutoBackup(id)
	}
	if body.Eco != nil {
		s.manager.ReloadEcoMonitor(id)
	}
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if s.manager.IsRunning(id) || inst.Status == models.StatusSleeping {
		_ = s.manager.Stop(id)
	}
	if err := s.store.DeleteInstance(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if inst.Path != "" {
		for attempt := 0; attempt < 3; attempt++ {
			if rmErr := os.RemoveAll(inst.Path); rmErr == nil {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleInstallServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetInstance(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	syncMode := r.URL.Query().Get("sync") == "true"
	if syncMode {
		if err := s.manager.InstallServer(r.Context(), id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		inst, _ := s.store.GetInstance(id)
		writeJSON(w, http.StatusOK, inst)
		return
	}
	go func() {
		_ = s.manager.InstallServer(context.Background(), id)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "installing"})
}

func (s *Server) handleStartServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if inst, err := s.store.GetInstance(id); err == nil {
		s.warnAddonIssuesToConsole(inst)
	}
	if err := s.manager.Start(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	inst, _ := s.store.GetInstance(id)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleStopServer(w http.ResponseWriter, r *http.Request) {
	if err := s.manager.Stop(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	inst, _ := s.store.GetInstance(r.PathValue("id"))
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleSleepServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.EnterSleepMode(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	inst, _ := s.store.GetInstance(id)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleRestartServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if inst, err := s.store.GetInstance(id); err == nil {
		s.warnAddonIssuesToConsole(inst)
	}
	if err := s.manager.Restart(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	inst, _ := s.store.GetInstance(id)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) warnAddonIssuesToConsole(inst models.ServerInstance) {
	list, err := addons.ListInstalledAddons(inst)
	if err != nil {
		return
	}
	for _, item := range list {
		if !item.Enabled {
			continue
		}
		if len(item.MissingDeps) > 0 {
			s.manager.AppendConsoleWarning(inst.ID, fmt.Sprintf(engine.Tr("[SekaiLab MC] UYARI: '%s' için eksik bağımlılık(lar): %s", "[SekaiLab MC] WARNING: Missing dependencies for '%s': %s"), item.Name, strings.Join(item.MissingDeps, ", ")))
		}
		for _, wMsg := range item.Warnings {
			s.manager.AppendConsoleWarning(inst.ID, fmt.Sprintf(engine.Tr("[SekaiLab MC] UYARI: '%s' -> %s", "[SekaiLab MC] WARNING: '%s' -> %s"), item.Name, wMsg))
		}
	}
}

func (s *Server) handleSendCommand(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.manager.SendCommand(r.PathValue("id"), body.Command); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

func (s *Server) handleGetMetrics(w http.ResponseWriter, r *http.Request) {
	m, err := s.manager.GetMetrics(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleGetPlayers(w http.ResponseWriter, r *http.Request) {
	m, err := s.manager.GetMetrics(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m.Players)
}

func (s *Server) handleGetProperties(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	props, err := engine.ReadProperties(inst.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, props)
}

func (s *Server) handleUpdateProperties(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var props map[string]string
	if err := json.NewDecoder(r.Body).Decode(&props); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	prevProps, _ := engine.ReadProperties(inst.Path)
	if err := engine.WriteProperties(inst.Path, props); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.manager.InvalidateMetricsCache(inst.ID)
	changed := false
	if lvl := strings.TrimSpace(props["level-name"]); lvl != "" && lvl != inst.ActiveWorld {
		inst.ActiveWorld = lvl
		changed = true
	}
	if inst.Engine == models.EnginePowerNukkitX {
		if xa, ok := props["xbox-auth"]; ok {
			inst.OfflineMode = strings.EqualFold(strings.TrimSpace(xa), "off") || strings.EqualFold(strings.TrimSpace(xa), "false")
			changed = true
		}
	} else if om, ok := props["online-mode"]; ok {
		inst.OfflineMode = strings.EqualFold(strings.TrimSpace(om), "false")
		changed = true
	}
	if changed {
		_ = s.store.SaveInstance(inst)
		_ = engine.SyncOfflineMode(inst)
	}
	liveApplied := s.manager.ApplyLiveProperties(inst.ID, prevProps, props)
	if len(liveApplied) > 0 {
		w.Header().Set("X-Sekai-Live-Applied", strings.Join(liveApplied, ","))
	}
	if r.URL.Query().Get("withMeta") == "true" {
		if liveApplied == nil {
			liveApplied = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"properties":  props,
			"liveApplied": liveApplied,
		})
		return
	}
	writeJSON(w, http.StatusOK, props)
}

func (s *Server) handleOptimizeServerLag(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	props, err := engine.OptimizeLowLagProperties(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, props)
}

// --- Multi-Store (Modrinth, Hangar, Spiget, CurseForge, URL) & Addons ---

func (s *Server) handleModrinthSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	mcVer := q.Get("mcVersion")
	loader := q.Get("loader")
	if strings.EqualFold(q.Get("engine"), string(models.EngineNeoForge)) || strings.EqualFold(loader, "neoforge") {
		mcVer = addons.EffectiveMCVersion(models.EngineNeoForge, mcVer)
	}
	res, err := addons.SearchModrinth(r.Context(), q.Get("query"), q.Get("projectType"), loader, mcVer, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSearchAddons(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	mcVer := q.Get("mcVersion")
	loader := q.Get("loader")
	if strings.EqualFold(q.Get("engine"), string(models.EngineNeoForge)) || strings.EqualFold(loader, "neoforge") {
		mcVer = addons.EffectiveMCVersion(models.EngineNeoForge, mcVer)
	}
	source := strings.TrimSpace(q.Get("source"))
	cfg := s.store.GetConfig()
	res, err := addons.SearchAddons(r.Context(), source, cfg.CurseForgeAPIKey, q.Get("query"), q.Get("projectType"), loader, mcVer, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleModrinthVersions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	loaders := addons.ExpandLoaderFilter(q.Get("loader"))
	mcVer := q.Get("mcVersion")
	if strings.EqualFold(q.Get("engine"), string(models.EngineNeoForge)) {
		mcVer = addons.EffectiveMCVersion(models.EngineNeoForge, mcVer)
	}
	versions, err := addons.ListProjectVersions(r.Context(), r.PathValue("projectId"), loaders, mcVer)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, versions)
}

func (s *Server) handleInstallModrinth(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		ProjectID string `json:"projectId"`
		VersionID string `json:"versionId"`
		Kind      string `json:"kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := addons.InstallModrinthProject(r.Context(), inst, body.ProjectID, body.VersionID, body.Kind)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mirrorInstalledAddonNames(inst, append(append([]string(nil), res.Installed...), res.Dependencies...))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleInstallStoreAddon(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Source    string `json:"source"`
		ProjectID string `json:"projectId"`
		VersionID string `json:"versionId"`
		URL       string `json:"url"`
		Kind      string `json:"kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var res models.AddonInstallResult
	switch strings.ToLower(strings.TrimSpace(body.Source)) {
	case "", "modrinth":
		res, err = addons.InstallModrinthProject(r.Context(), inst, body.ProjectID, body.VersionID, body.Kind)
	case "hangar":
		res, err = addons.InstallHangarProject(r.Context(), inst, body.ProjectID, body.Kind)
	case "spiget", "spigot":
		res, err = addons.InstallSpigetResource(r.Context(), inst, body.ProjectID, body.Kind)
	case "curseforge":
		cfg := s.store.GetConfig()
		res, err = addons.InstallCurseForgeMod(r.Context(), cfg.CurseForgeAPIKey, inst, body.ProjectID, body.Kind)
	case "url", "github":
		targetURL := strings.TrimSpace(body.URL)
		if targetURL == "" {
			targetURL = strings.TrimSpace(body.ProjectID)
		}
		res, err = addons.InstallAddonFromURL(r.Context(), inst, targetURL, body.Kind)
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("desteklenmeyen magaza kaynagi: %s", body.Source))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mirrorInstalledAddonNames(inst, append(append([]string(nil), res.Installed...), res.Dependencies...))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListAddons(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	list, err := addons.ListInstalledAddons(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleUploadAddon(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err := r.ParseMultipartForm(256 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "dosya secilmedi")
		return
	}
	defer file.Close()
	kind := r.FormValue("kind")
	name, destPaths, effectiveKind, err := addons.InstallUploadedAddonWithPath(inst, header.Filename, file, kind)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var agg models.AddonInstallResult
	agg.Installed = []string{name}
	for _, dp := range destPaths {
		if fi, stErr := os.Stat(dp); stErr == nil && !fi.IsDir() {
			s.mirrorFileToArchive("mods", filepath.Base(dp), dp)
		}
		depRes := addons.ResolveUploadedAddonDependencies(r.Context(), inst, dp, effectiveKind)
		for _, d := range depRes.Dependencies {
			agg.Dependencies = append(agg.Dependencies, d)
		}
		for _, md := range depRes.MissingDependencies {
			agg.MissingDependencies = append(agg.MissingDependencies, md)
		}
		for _, wMsg := range depRes.Warnings {
			agg.Warnings = append(agg.Warnings, wMsg)
		}
	}
	writeJSON(w, http.StatusOK, agg)
}

func (s *Server) handleToggleAddon(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled, err := addons.ToggleAddon(inst, body.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
}

func (s *Server) handleDeleteAddon(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		writeError(w, http.StatusBadRequest, "path parametresi gerekli")
		return
	}
	if err := addons.DeleteAddon(inst, relPath); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Packs & Shaders ---

func (s *Server) handleListPacks(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	packs, err := addons.ListPacks(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, packs)
}

func (s *Server) handleUploadPack(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err := r.ParseMultipartForm(256 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "dosya secilmedi")
		return
	}
	defer file.Close()
	pack, err := addons.SavePackFile(inst, header.Filename, file)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, pack)
}

func (s *Server) handleApplyPack(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Filename string `json:"filename"`
		BaseURL  string `json:"baseUrl"`
		Required bool   `json:"required"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.BaseURL) == "" {
		cfg := s.store.GetConfig()
		body.BaseURL = fmt.Sprintf("http://%s:%d", engine.DetectLocalLANIP(), cfg.APIPort)
	}
	props, err := addons.ApplyResourcePack(inst, body.Filename, body.BaseURL, body.Required)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, props)
}

func (s *Server) handleExportMRPack(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	tmp, err := os.CreateTemp("", "sekailab-mrpack-*.mrpack")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	if err := addons.ExportClientMRPack(inst, tmpPath); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-client.mrpack\"", inst.ID))
	http.ServeFile(w, r, tmpPath)
}

func isPlayerOnline(players []models.PlayerInfo, name string) bool {
	for _, p := range players {
		if strings.EqualFold(strings.TrimSpace(p.Name), name) {
			return true
		}
	}
	return false
}

func (s *Server) handleListCustomSkins(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	mode := addons.SkinModeForEngine(inst.Engine)
	switch mode {
	case "bedrock_pack":
		writeJSON(w, http.StatusOK, models.CustomSkinsResponse{
			Supported:    true,
			Mode:         mode,
			HasPlugin:    true,
			Skins:        addons.ListBedrockSkins(inst),
			KnownPlayers: []string{},
		})
	case "skinsrestorer":
		metrics, _ := s.manager.GetMetrics(id)
		writeJSON(w, http.StatusOK, models.CustomSkinsResponse{
			Supported:    true,
			Mode:         mode,
			HasPlugin:    addons.HasSkinsRestorerPlugin(inst),
			Skins:        addons.ListCustomSkins(inst),
			KnownPlayers: addons.ListKnownPlayerNames(inst, metrics.Players),
			Assignments:  addons.LoadPlayerSkinAssignments(inst.Path),
		})
	default:
		writeJSON(w, http.StatusOK, models.CustomSkinsResponse{
			Supported:    false,
			Mode:         "unsupported",
			HasPlugin:    false,
			Skins:        []models.CustomSkinInfo{},
			KnownPlayers: []string{},
		})
	}
}

func (s *Server) handleUploadCustomPNGSkin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	mode := addons.SkinModeForEngine(inst.Engine)
	if mode == "unsupported" {
		writeError(w, http.StatusBadRequest, "ozel PNG skin yukleme bu sunucu motorunda desteklenmiyor")
		return
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "PNG dosyasi secilmedi")
		return
	}
	defer file.Close()

	rawBytes, err := io.ReadAll(io.LimitReader(file, (4<<20)+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(rawBytes) > 4<<20 {
		writeError(w, http.StatusBadRequest, "PNG skin dosyasi en fazla 4 MB olabilir")
		return
	}

	skinName := strings.TrimSpace(r.FormValue("skinName"))
	if skinName == "" && header != nil {
		skinName = strings.TrimSuffix(header.Filename, filepath.Ext(header.Filename))
	}
	variant := strings.TrimSpace(r.FormValue("variant"))
	playerName := strings.TrimSpace(r.FormValue("playerName"))

	payload, statusCode, err := s.saveServerSkinPNG(r.Context(), inst, skinName, variant, playerName, rawBytes)
	if err != nil {
		writeError(w, statusCode, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleSearchOnlineSkins(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	page, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	if page < 1 {
		page = 1
	}
	res, err := addons.SearchOnlineSkinsWithOptions(r.Context(), q, source, mode, page)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func isDisallowedSkinInputErr(hash string, err error) bool {
	if err == nil || addons.ExtractTextureHash(hash) != "" {
		return false
	}
	msgLower := strings.ToLower(err.Error())
	return strings.Contains(msgLower, "geçersiz") ||
		strings.Contains(msgLower, "izin verilmeyen") ||
		strings.Contains(msgLower, "disallowed") ||
		strings.Contains(msgLower, "invalid") ||
		strings.Contains(msgLower, "missing") ||
		strings.Contains(msgLower, "https")
}

func (s *Server) handleRenderOnlineSkinPreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawURL := strings.TrimSpace(q.Get("url"))
	hash := strings.TrimSpace(q.Get("hash"))
	variant := strings.ToLower(strings.TrimSpace(q.Get("variant")))
	if variant != "slim" {
		variant = "classic"
	}

	cacheKey := variant + "|" + strings.ToLower(hash) + "|" + rawURL
	now := time.Now()

	s.skinPreviewMu.Lock()
	if s.skinPreviewCache != nil {
		if entry, ok := s.skinPreviewCache[cacheKey]; ok && now.Sub(entry.createdAt) < 30*time.Minute && len(entry.data) > 0 {
			data := entry.data
			s.skinPreviewMu.Unlock()
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(data)
			return
		}
	}
	s.skinPreviewMu.Unlock()

	rawPNG, err := addons.DownloadOnlineSkinPNG(r.Context(), hash, rawURL)
	if err != nil {
		status := http.StatusBadGateway
		if isDisallowedSkinInputErr(hash, err) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}

	rendered, err := addons.RenderSkinFrontPreviewPNG(rawPNG, variant == "slim", 256)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	s.skinPreviewMu.Lock()
	if s.skinPreviewCache == nil {
		s.skinPreviewCache = make(map[string]cachedSkinPreview)
	}
	if len(s.skinPreviewCache) >= 256 {
		for k, v := range s.skinPreviewCache {
			if now.Sub(v.createdAt) >= 30*time.Minute {
				delete(s.skinPreviewCache, k)
			}
		}
		if len(s.skinPreviewCache) >= 256 {
			deleted := 0
			for k := range s.skinPreviewCache {
				delete(s.skinPreviewCache, k)
				deleted++
				if deleted >= 64 {
					break
				}
			}
		}
	}
	s.skinPreviewCache[cacheKey] = cachedSkinPreview{data: rendered, createdAt: now}
	s.skinPreviewMu.Unlock()

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(rendered)
}

func (s *Server) handleDownloadOnlineSkin(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rawURL := strings.TrimSpace(q.Get("url"))
	hash := strings.TrimSpace(q.Get("hash"))
	baseName := addons.SanitizeSkinName(q.Get("name"))
	if baseName == "" || baseName == "skin" {
		if h := addons.ExtractTextureHash(hash); h != "" && len(h) >= 8 {
			baseName = "skin_" + h[:8]
		} else {
			baseName = "skin"
		}
	}

	rawBytes, err := addons.DownloadOnlineSkinPNG(r.Context(), hash, rawURL)
	if err != nil {
		status := http.StatusBadGateway
		if isDisallowedSkinInputErr(hash, err) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}

	contentType := http.DetectContentType(rawBytes)
	ext := ".png"
	switch contentType {
	case "image/webp":
		ext = ".webp"
	case "image/jpeg":
		ext = ".jpg"
	case "image/gif":
		ext = ".gif"
	case "image/png":
		ext = ".png"
	default:
		contentType = "image/png"
	}

	s.mirrorBytesToArchive("skins", baseName+ext, rawBytes)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s%s"`, baseName, ext))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(rawBytes)
}

func (s *Server) handleImportOnlineSkin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Name        string `json:"name"`
		TextureHash string `json:"textureHash"`
		DownloadURL string `json:"downloadUrl"`
		Variant     string `json:"variant"`
		PlayerName  string `json:"playerName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rawBytes, err := addons.DownloadOnlineSkinPNG(r.Context(), body.TextureHash, body.DownloadURL)
	if err != nil {
		status := http.StatusBadGateway
		if isDisallowedSkinInputErr(body.TextureHash, err) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	payload, statusCode, err := s.saveServerSkinPNG(r.Context(), inst, body.Name, body.Variant, body.PlayerName, rawBytes)
	if err != nil {
		writeError(w, statusCode, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) saveServerSkinPNG(ctx context.Context, inst models.ServerInstance, skinName, variant, playerName string, rawBytes []byte) (map[string]any, int, error) {
	mode := addons.SkinModeForEngine(inst.Engine)
	if mode == "unsupported" {
		return nil, http.StatusBadRequest, fmt.Errorf("ozel PNG skin yukleme bu sunucu motorunda desteklenmiyor")
	}

	if mode == "bedrock_pack" {
		info, err := addons.SaveBedrockSkinPNG(inst, skinName, variant, rawBytes)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		s.mirrorBytesToArchive("skins", info.Name+".png", rawBytes)
		return map[string]any{
			"skin":    info,
			"mode":    mode,
			"resized": false,
		}, http.StatusOK, nil
	}

	normalized, resized, err := addons.NormalizeMinecraftSkinPNG(rawBytes)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	val, sig, _, _, err := addons.UploadPNGToMineSkin(ctx, normalized, variant)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	info, err := addons.SaveSkinsRestorerCustomSkin(inst, skinName, val, sig)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	s.mirrorBytesToArchive("skins", info.Name+".png", rawBytes)

	hasPlugin := addons.HasSkinsRestorerPlugin(inst)
	appliedLive := false
	queuedForJoin := false
	appliedTo := ""
	cleanPlayer := strings.TrimSpace(playerName)
	if cleanPlayer != "" {
		metrics, _ := s.manager.GetMetrics(inst.ID)
		known := addons.ListKnownPlayerNames(inst, metrics.Players)
		target := addons.ResolveTargetPlayerName(cleanPlayer, known)
		if target != "" {
			_ = addons.SavePlayerSkinAssignment(inst, target, info.Name)
			appliedTo = target
			if hasPlugin && s.manager.IsRunning(inst.ID) && isPlayerOnline(metrics.Players, target) {
				if cmdErr := s.manager.SendCommand(inst.ID, fmt.Sprintf("skin set %s %s", info.Name, target)); cmdErr == nil {
					appliedLive = true
				}
			}
			queuedForJoin = !appliedLive
		}
	}

	return map[string]any{
		"skin":          info,
		"mode":          mode,
		"resized":       resized,
		"appliedTo":     appliedTo,
		"appliedLive":   appliedLive,
		"queuedForJoin": queuedForJoin,
		"hasPlugin":     hasPlugin,
	}, http.StatusOK, nil
}

func (s *Server) handleApplyCustomSkin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if addons.SkinModeForEngine(inst.Engine) != "skinsrestorer" {
		writeError(w, http.StatusBadRequest, "ozel skin atama yalnizca Paper, Purpur, Fabric ve NeoForge sunucularinda desteklenir")
		return
	}
	var body struct {
		SkinName   string `json:"skinName"`
		PlayerName string `json:"playerName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	metrics, _ := s.manager.GetMetrics(id)
	known := addons.ListKnownPlayerNames(inst, metrics.Players)
	target := addons.ResolveTargetPlayerName(body.PlayerName, known)
	if target == "" {
		writeError(w, http.StatusBadRequest, "gecerli bir oyuncu adi girin")
		return
	}
	hasPlugin := addons.HasSkinsRestorerPlugin(inst)
	online := s.manager.IsRunning(id) && isPlayerOnline(metrics.Players, target)
	appliedLive := false
	safeSkin := ""

	if strings.TrimSpace(body.SkinName) == "" {
		if err := addons.ClearPlayerSkinAssignment(inst, target); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if hasPlugin && online {
			if cmdErr := s.manager.SendCommand(id, fmt.Sprintf("skin clear %s", target)); cmdErr == nil {
				appliedLive = true
			}
		}
	} else {
		safeSkin = addons.SanitizeSkinName(body.SkinName)
		if err := addons.SavePlayerSkinAssignment(inst, target, safeSkin); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if hasPlugin && online {
			if cmdErr := s.manager.SendCommand(id, fmt.Sprintf("skin set %s %s", safeSkin, target)); cmdErr == nil {
				appliedLive = true
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied":       true,
		"appliedLive":   appliedLive,
		"queuedForJoin": !appliedLive,
		"skinName":      safeSkin,
		"playerName":    target,
	})
}

func (s *Server) handleInstallSkinsPlugin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if addons.SkinModeForEngine(inst.Engine) != "skinsrestorer" {
		writeError(w, http.StatusBadRequest, "SkinsRestorer yalnizca Paper, Purpur, Fabric ve NeoForge sunucularda kurulabilir")
		return
	}
	if s.manager.IsRunning(id) {
		writeError(w, http.StatusBadRequest, "SkinsRestorer kurmak veya guncellemek icin once sunucuyu durdurun")
		return
	}
	ver, err := engine.InstallSkinsRestorerForInstance(r.Context(), inst, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": true,
		"version":   ver,
		"hasPlugin": addons.HasSkinsRestorerPlugin(inst),
	})
}

func (s *Server) handleServeCustomSkinImage(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rawName, err := url.PathUnescape(r.PathValue("name"))
	if err != nil {
		rawName = r.PathValue("name")
	}
	safeTarget := addons.SanitizeSkinName(rawName)
	asAttachment := r.URL.Query().Get("download") == "1"

	imgPath := addons.BedrockSkinPNGPath(inst, rawName)
	if _, statErr := os.Stat(imgPath); statErr == nil {
		if r.URL.Query().Get("preview") == "1" {
			if rawPNG, rErr := os.ReadFile(imgPath); rErr == nil {
				variant := strings.TrimSpace(r.URL.Query().Get("variant"))
				if variant == "" {
					for _, item := range addons.ListBedrockSkins(inst) {
						if strings.EqualFold(item.Name, safeTarget) {
							variant = item.Variant
							break
						}
					}
				}
				if rendered, renErr := addons.RenderSkinFrontPreviewPNG(rawPNG, strings.EqualFold(variant, "slim"), 256); renErr == nil {
					w.Header().Set("Content-Type", "image/png")
					w.Header().Set("Cache-Control", "no-cache")
					_, _ = w.Write(rendered)
					return
				}
			}
		}
		w.Header().Set("Content-Type", "image/png")
		if asAttachment {
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.png"`, safeTarget))
		}
		http.ServeFile(w, r, imgPath)
		return
	}

	if addons.SkinModeForEngine(inst.Engine) == "skinsrestorer" {
		var texURL string
		for _, item := range addons.ListCustomSkins(inst) {
			if strings.EqualFold(item.Name, rawName) || strings.EqualFold(addons.SanitizeSkinName(item.Name), safeTarget) {
				texURL = item.TextureURL
				break
			}
		}
		if strings.TrimSpace(texURL) != "" {
			rawPNG, dlErr := addons.DownloadOnlineSkinPNG(r.Context(), "", texURL)
			if dlErr != nil {
				writeError(w, http.StatusBadGateway, dlErr.Error())
				return
			}
			w.Header().Set("Content-Type", "image/png")
			if asAttachment {
				w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.png"`, safeTarget))
			}
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(rawPNG)
			return
		}
	}

	http.NotFound(w, r)
}

func (s *Server) handleExportBedrockSkinPack(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if addons.SkinModeForEngine(inst.Engine) != "bedrock_pack" {
		writeError(w, http.StatusBadRequest, "Bedrock .mcpack disa aktarma yalnizca BDS/PowerNukkitX icin desteklenir")
		return
	}
	onlySkin := strings.TrimSpace(r.URL.Query().Get("skin"))
	tmp, err := os.CreateTemp("", "sekailab-skinpack-*.mcpack")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	if err := addons.ExportBedrockSkinPack(inst, onlySkin, tmpPath); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	dlName := inst.ID + "-skins.mcpack"
	if onlySkin != "" {
		dlName = addons.SanitizeSkinName(onlySkin) + ".mcpack"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", dlName))
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, tmpPath)
}

func (s *Server) handleDeleteCustomSkin(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	rawName, err := url.PathUnescape(r.PathValue("name"))
	if err != nil {
		rawName = r.PathValue("name")
	}
	switch addons.SkinModeForEngine(inst.Engine) {
	case "bedrock_pack":
		if err := addons.DeleteBedrockSkin(inst, rawName); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "skinsrestorer":
		if err := addons.DeleteCustomSkin(inst, rawName); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		addons.RemoveAssignmentsForSkin(inst, rawName)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleServePackFile(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rawName, err := url.PathUnescape(r.PathValue("filename"))
	if err != nil {
		rawName = r.PathValue("filename")
	}
	safeName := filepath.Base(rawName)
	full := filepath.Join(addons.ResolvePacksDir(inst.Path), safeName)
	if _, err := os.Stat(full); err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, full)
}

// --- Worlds & Backups ---

func (s *Server) handleListWorlds(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	list, err := worlds.ListWorlds(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleImportWorld(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err := r.ParseMultipartForm(512 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "dunya arsivi secilmedi")
		return
	}
	defer file.Close()

	tmp, err := os.CreateTemp("", "sekailab-wimport-*.zip")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, file); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp.Close()
	defer os.Remove(tmpPath)

	worldName := r.FormValue("name")
	if strings.TrimSpace(worldName) == "" {
		worldName = header.Filename
	}
	imported, err := worlds.ImportWorld(inst, tmpPath, worldName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": imported})
}

func (s *Server) handleSwitchWorld(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := worlds.SwitchActiveWorld(inst, body.Name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	inst.ActiveWorld = body.Name
	_ = s.store.SaveInstance(inst)
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) handleExportWorld(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	worldName := r.PathValue("name")
	tmp, err := os.CreateTemp("", "sekailab-wexport-*.zip")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	if err := worlds.ExportWorldZip(inst, worldName, tmpPath); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.zip\"", filepath.Base(worldName)))
	http.ServeFile(w, r, tmpPath)
}

func (s *Server) handleDeleteWorld(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if s.manager.IsRunning(id) {
		writeError(w, http.StatusConflict, "calisan sunucudaki dunya silinemez, once sunucuyu durdurun")
		return
	}
	if err := worlds.DeleteWorld(inst, r.PathValue("name")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	list, err := worlds.ListBackups(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleTriggerLiveBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if s.manager.IsRunning(id) {
		info, liveErr := s.manager.PerformLiveBackup(r.Context(), id, false)
		if liveErr != nil {
			status := http.StatusInternalServerError
			if strings.Contains(liveErr.Error(), "zaten devam ediyor") || strings.Contains(liveErr.Error(), "already in progress") {
				status = http.StatusConflict
			}
			writeError(w, status, liveErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, info)
		return
	}
	info, _, bErr := worlds.CreateAutoBackup(inst, inst.AutoBackup.MaxKeep)
	if bErr != nil {
		writeError(w, http.StatusBadRequest, bErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		WorldName string `json:"worldName"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	info, err := worlds.CreateBackup(inst, body.WorldName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if info.Filename != "" {
		backupPath := filepath.Join(inst.Path, "backups", filepath.Base(info.Filename))
		s.mirrorFileToArchive("worlds", info.Filename, backupPath)
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if s.manager.IsRunning(id) {
		writeError(w, http.StatusConflict, "yedekten geri donmeden once sunucuyu durdurun")
		return
	}
	if err := worlds.RestoreBackup(inst, r.PathValue("filename")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"restored": true})
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err := worlds.DeleteBackup(inst, r.PathValue("filename")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Worldline Branching Graph ---

func (s *Server) handleGetWorldlines(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	graph, err := worlds.LoadWorldlineGraph(inst)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (s *Server) handleCreateWorldline(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		ParentID    string  `json:"parentId"`
		Name        string  `json:"name"`
		Note        string  `json:"note"`
		Divergence  string  `json:"divergence"`
		AccentColor string  `json:"accentColor"`
		SwitchToNew *bool   `json:"switchToNew"`
		X           float64 `json:"x"`
		Y           float64 `json:"y"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	opts := worlds.CreateWorldlineOpts{
		ParentID:    body.ParentID,
		Name:        body.Name,
		Note:        body.Note,
		Divergence:  body.Divergence,
		AccentColor: body.AccentColor,
		SwitchToNew: body.SwitchToNew,
		X:           body.X,
		Y:           body.Y,
	}

	var graph models.WorldlineGraph
	var node models.WorldlineNode
	createFn := func(latest models.ServerInstance) error {
		var cErr error
		graph, node, cErr = worlds.CreateWorldlineBranch(latest, opts)
		return cErr
	}

	needFlush := false
	if s.manager.IsRunning(id) {
		curGraph, gErr := worlds.LoadWorldlineGraph(inst)
		if gErr == nil && (strings.TrimSpace(opts.ParentID) == "" || strings.TrimSpace(opts.ParentID) == curGraph.ActiveNodeID) {
			needFlush = true
		}
	}

	if needFlush {
		if fErr := s.manager.WithLiveWorldFlush(r.Context(), id, createFn); fErr != nil {
			writeError(w, http.StatusBadRequest, fErr.Error())
			return
		}
	} else if cErr := createFn(inst); cErr != nil {
		writeError(w, http.StatusBadRequest, cErr.Error())
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"graph": graph,
		"node":  node,
	})
}

func (s *Server) handleUpdateWorldlineLayout(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Points []models.WorldlineLayoutPoint `json:"points"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	graph, err := worlds.UpdateWorldlineLayout(inst, body.Points)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (s *Server) handleUpdateWorldlineNode(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Name        *string `json:"name"`
		Note        *string `json:"note"`
		Divergence  *string `json:"divergence"`
		AccentColor *string `json:"accentColor"`
		ParentID    *string `json:"parentId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	graph, err := worlds.UpdateWorldlineNode(inst, r.PathValue("nodeId"), worlds.WorldlineNodePatch{
		Name:        body.Name,
		Note:        body.Note,
		Divergence:  body.Divergence,
		AccentColor: body.AccentColor,
		ParentID:    body.ParentID,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (s *Server) handleSwitchWorldline(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	nodeId := r.PathValue("nodeId")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	var body struct {
		AutoSaveCurrent *bool `json:"autoSaveCurrent"`
		AutoStop        bool  `json:"autoStop"`
		AutoRestart     bool  `json:"autoRestart"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	autoSave := true
	if body.AutoSaveCurrent != nil {
		autoSave = *body.AutoSaveCurrent
	}

	wasRunning := s.manager.IsRunning(id)
	if wasRunning && !body.AutoStop {
		writeError(w, http.StatusConflict, "sunucu calisirken dunya cizgisi degistirilemez, once sunucuyu durdurun")
		return
	}
	if wasRunning && body.AutoStop {
		if err := s.manager.Stop(id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		inst, _ = s.store.GetInstance(id)
	}

	graph, err := worlds.SwitchWorldline(inst, nodeId, autoSave)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	for _, n := range graph.Nodes {
		if n.ID == graph.ActiveNodeID && n.WorldName != "" && n.WorldName != inst.ActiveWorld {
			inst.ActiveWorld = n.WorldName
			_ = s.store.SaveInstance(inst)
			break
		}
	}

	if wasRunning && body.AutoStop && body.AutoRestart {
		if sErr := s.manager.Start(id); sErr != nil {
			writeError(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		inst, _ = s.store.GetInstance(id)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"graph":  graph,
		"server": inst,
	})
}

func (s *Server) handleServeWorldlineThumbnail(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	path, mime, err := worlds.WorldlineThumbnailPath(inst, r.PathValue("nodeId"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}

func (s *Server) handleUploadWorldlineThumbnail(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	nodeID := r.PathValue("nodeId")
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "onizleme gorseli secilmedi")
			return
		}
		defer file.Close()
		rawBytes, err := io.ReadAll(io.LimitReader(file, (9<<20)+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		graph, err := worlds.SaveWorldlineCustomThumbnail(inst, nodeID, rawBytes)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, graph)
		return
	}

	var body struct {
		RefreshFromWorld bool `json:"refreshFromWorld"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.RefreshFromWorld {
		writeError(w, http.StatusBadRequest, "gorsel yukleyin veya refreshFromWorld=true gonderin")
		return
	}
	graph, err := worlds.RefreshWorldlineThumbnail(inst, nodeID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

func (s *Server) handleDeleteWorldlineNode(w http.ResponseWriter, r *http.Request) {
	inst, err := s.store.GetInstance(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	graph, err := worlds.DeleteWorldlineNode(inst, r.PathValue("nodeId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, graph)
}

// --- Network & Tunnels ---

func (s *Server) handleNetworkDiagnostics(w http.ResponseWriter, r *http.Request) {
	diag := network.RunDiagnostics(r.Context())
	writeJSON(w, http.StatusOK, diag)
}

func (s *Server) handleUPnPMap(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
		Desc     string `json:"desc"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Protocol == "" {
		body.Protocol = "TCP"
	}
	if body.Desc == "" {
		body.Desc = "SekaiLab MC"
	}
	if err := network.MapPortUPnP(r.Context(), body.Port, strings.ToUpper(body.Protocol), body.Desc); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"mapped": true})
}

func (s *Server) handleUPnPUnmap(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Protocol == "" {
		body.Protocol = "TCP"
	}
	if err := network.UnmapPortUPnP(r.Context(), body.Port, strings.ToUpper(body.Protocol)); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"unmapped": true})
}

func (s *Server) handlePlayitStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.playit.Status())
}

func (s *Server) handlePlayitInstall(w http.ResponseWriter, r *http.Request) {
	st, err := s.playit.Install(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePlayitStart(w http.ResponseWriter, r *http.Request) {
	if err := s.playit.Start(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.playit.Status())
}

func (s *Server) handlePlayitStop(w http.ResponseWriter, r *http.Request) {
	if err := s.playit.Stop(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.playit.Status())
}

func (s *Server) handlePlayitReset(w http.ResponseWriter, r *http.Request) {
	st, err := s.playit.ResetAndClaim(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePlayitSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code      string `json:"code"`
		SecretKey string `json:"secretKey"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	input := strings.TrimSpace(body.Code)
	if input == "" {
		input = strings.TrimSpace(body.SecretKey)
	}
	st, err := s.playit.ApplySetupInput(r.Context(), input)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePortwarpStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("refresh") == "1" {
		writeJSON(w, http.StatusOK, s.portwarp.RefreshAuth(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, s.portwarp.Status())
}

func (s *Server) handlePortwarpInstall(w http.ResponseWriter, r *http.Request) {
	st, err := s.portwarp.Install(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePortwarpLogin(w http.ResponseWriter, r *http.Request) {
	st, err := s.portwarp.StartLogin(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePortwarpLogout(w http.ResponseWriter, r *http.Request) {
	st, err := s.portwarp.Logout(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePortwarpStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Selector string `json:"selector"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	st, err := s.portwarp.Start(body.Selector)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePortwarpStop(w http.ResponseWriter, r *http.Request) {
	_ = s.portwarp.Stop()
	writeJSON(w, http.StatusOK, s.portwarp.Status())
}

func (s *Server) handleE4mcStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.e4mc.Status())
}

func (s *Server) handleE4mcStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BrokerURL string `json:"brokerUrl"`
		LocalPort int    `json:"localPort"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.LocalPort <= 0 {
		body.LocalPort = 25565
	}
	st, err := s.e4mc.Start(body.BrokerURL, body.LocalPort)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleE4mcStop(w http.ResponseWriter, r *http.Request) {
	_ = s.e4mc.Stop()
	writeJSON(w, http.StatusOK, s.e4mc.Status())
}

func (s *Server) handleBoreStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.bore.Status())
}

func (s *Server) handleBoreStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerHost string `json:"serverHost"`
		LocalPort  int    `json:"localPort"`
		Secret     string `json:"secret"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.LocalPort <= 0 {
		body.LocalPort = 25565
	}
	st, err := s.bore.Start(body.ServerHost, body.LocalPort, body.Secret)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleBoreStop(w http.ResponseWriter, r *http.Request) {
	_ = s.bore.Stop()
	writeJSON(w, http.StatusOK, s.bore.Status())
}

func (s *Server) handleP2PStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.p2p.Status())
}

func (s *Server) handleP2PHost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerName       string `json:"serverName"`
		LocalJavaPort    int    `json:"localJavaPort"`
		LocalBedrockPort int    `json:"localBedrockPort"`
		WantJava         bool   `json:"wantJava"`
		WantBedrock      bool   `json:"wantBedrock"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if !body.WantJava && !body.WantBedrock {
		body.WantJava = true
	}
	if body.WantJava && body.LocalJavaPort <= 0 {
		body.LocalJavaPort = 25565
	}
	if body.WantBedrock && body.LocalBedrockPort <= 0 {
		body.LocalBedrockPort = 19132
	}
	cfg := s.store.GetConfig()
	var turnServers []network.TURNServerConfig
	if cfg.TURNRelayEnabled() {
		turnServers = network.ResolveTURNConfigs(r.Context(), cfg)
	}
	st, err := s.p2p.StartHost(network.P2PHostOptions{
		ServerName:       body.ServerName,
		LocalJavaPort:    body.LocalJavaPort,
		LocalBedrockPort: body.LocalBedrockPort,
		WantJava:         body.WantJava,
		WantBedrock:      body.WantBedrock,
		TURNServers:      turnServers,
		DisableTURN:      !cfg.TURNRelayEnabled(),
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleP2PJoin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RoomCode             string `json:"roomCode"`
		PeerName             string `json:"peerName"`
		PreferredJavaPort    int    `json:"preferredJavaPort"`
		PreferredBedrockPort int    `json:"preferredBedrockPort"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := network.NormalizeRoomCode(body.RoomCode); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.store.GetConfig()
	var turnServers []network.TURNServerConfig
	if cfg.TURNRelayEnabled() {
		turnServers = network.ResolveTURNConfigs(r.Context(), cfg)
	}
	st, err := s.p2p.StartJoin(network.P2PJoinOptions{
		RoomCode:             body.RoomCode,
		PeerName:             body.PeerName,
		PreferredJavaPort:    body.PreferredJavaPort,
		PreferredBedrockPort: body.PreferredBedrockPort,
		TURNServers:          turnServers,
		DisableTURN:          !cfg.TURNRelayEnabled(),
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleP2PStop(w http.ResponseWriter, r *http.Request) {
	_ = s.p2p.Stop()
	writeJSON(w, http.StatusOK, s.p2p.Status())
}

func (s *Server) handlePinggyStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.pinggy.Status())
}

func (s *Server) handlePinggyStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Region    string `json:"region"`
		Token     string `json:"token"`
		LocalPort int    `json:"localPort"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.LocalPort <= 0 {
		body.LocalPort = 25565
	}
	st, err := s.pinggy.Start(body.Region, body.Token, body.LocalPort)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePinggyStop(w http.ResponseWriter, r *http.Request) {
	_ = s.pinggy.Stop()
	writeJSON(w, http.StatusOK, s.pinggy.Status())
}

func (s *Server) handleAutoStartTunnel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LocalJavaPort    int  `json:"localJavaPort"`
		LocalBedrockPort int  `json:"localBedrockPort"`
		WantJava         bool `json:"wantJava"`
		WantBedrock      bool `json:"wantBedrock"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.LocalJavaPort <= 0 {
		body.LocalJavaPort = 25565
	}
	if body.LocalBedrockPort <= 0 {
		body.LocalBedrockPort = 19132
	}
	if !body.WantJava && !body.WantBedrock {
		body.WantJava = true
	}

	_ = s.e4mc.Stop()
	_ = s.pinggy.Stop()
	_ = s.bore.Stop()

	if body.WantJava {
		e4mcSt, eErr := s.e4mc.Start("", body.LocalJavaPort)
		if eErr == nil && e4mcSt.Running {
			writeJSON(w, http.StatusOK, models.AutoTunnelResult{
				Provider:    "e4mc",
				NodeID:      "e4mc (" + e4mcSt.Region + ")",
				LatencyMs:   e4mcSt.LatencyMs,
				JavaAddress: e4mcSt.Domain,
				E4mc:        &e4mcSt,
			})
			return
		}

		var reason string
		if eErr != nil {
			reason = eErr.Error()
		}

		pinggySt, pErr := s.pinggy.Start("eu", "", body.LocalJavaPort)
		if pErr == nil && pinggySt.Running {
			writeJSON(w, http.StatusOK, models.AutoTunnelResult{
				Provider:       "pinggy",
				NodeID:         "pinggy.io (" + pinggySt.Region + ")",
				LatencyMs:      pinggySt.LatencyMs,
				JavaAddress:    pinggySt.Address,
				FallbackReason: reason,
				Pinggy:         &pinggySt,
			})
			return
		}

		boreSt, bErr := s.bore.Start("bore.pub", body.LocalJavaPort, "")
		if bErr == nil && boreSt.Running {
			if pErr != nil {
				reason = fmt.Sprintf("%s; pinggy=%v", reason, pErr)
			}
			writeJSON(w, http.StatusOK, models.AutoTunnelResult{
				Provider:       "bore",
				NodeID:         "bore.pub",
				LatencyMs:      boreSt.LatencyMs,
				JavaAddress:    boreSt.Address,
				FallbackReason: reason,
				Bore:           &boreSt,
			})
			return
		}
		writeError(w, http.StatusBadGateway, fmt.Sprintf(engine.Tr("tüm tüneller başarısız: e4mc=(%v) pinggy=(%v) bore=(%v)", "all tunnels failed: e4mc=(%v) pinggy=(%v) bore=(%v)"), eErr, pErr, bErr))
		return
	}

	writeError(w, http.StatusBadGateway, engine.Tr("saf Bedrock (UDP) için Ağ & Tünel sekmesinden Direkt P2P Odası açın veya playit.gg başlatın", "for pure Bedrock (UDP), open a Direct P2P Room or start playit.gg under the Network & Tunnel tab"))
}

// --- WebSocket ---

func (s *Server) handleWSConsole(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetInstance(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	shutdownCh := s.getShutdownCh()

	ch, history, unsub := s.manager.Subscribe(id)
	defer unsub()

	_ = conn.WriteJSON(models.WSMessage{Type: "history", Data: history})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var incoming struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			}
			if err := conn.ReadJSON(&incoming); err != nil {
				return
			}
			if incoming.Type == "command" && strings.TrimSpace(incoming.Command) != "" {
				_ = s.manager.SendCommand(id, incoming.Command)
			}
		}
	}()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-shutdownCh:
			return
		case <-done:
			return
		case msg := <-ch:
			if err := conn.WriteJSON(msg); err != nil {
				return
			}
		case <-ticker.C:
			if m, err := s.manager.GetMetrics(id); err == nil {
				if err := conn.WriteJSON(models.WSMessage{Type: "metrics", Data: m}); err != nil {
					return
				}
			}
		}
	}
}

func (s *Server) handleIrohStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.iroh.Status())
}

func (s *Server) handleIrohInstall(w http.ResponseWriter, r *http.Request) {
	st, err := s.iroh.Install(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleIrohHost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerID         string `json:"serverId"`
		LocalPort        int    `json:"localPort"`
		LocalJavaPort    int    `json:"localJavaPort"`
		LocalBedrockPort int    `json:"localBedrockPort"`
		WantJava         *bool  `json:"wantJava"`
		WantBedrock      *bool  `json:"wantBedrock"`
		ServerName       string `json:"serverName"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	opts := network.IrohHostOptions{
		JavaPort:    body.LocalJavaPort,
		BedrockPort: body.LocalBedrockPort,
		ServerName:  body.ServerName,
	}
	if opts.JavaPort <= 0 && body.LocalPort > 0 {
		opts.JavaPort = body.LocalPort
	}

	if body.ServerID != "" {
		if inst, err := s.store.GetInstance(body.ServerID); err == nil {
			isPureBedrock := inst.Engine == models.EngineBDS || inst.Engine == models.EnginePowerNukkitX
			isCrossPlay := !isPureBedrock && inst.CrossPlay.Enabled
			opts.WantJava = !isPureBedrock
			opts.WantBedrock = isPureBedrock || isCrossPlay

			if opts.JavaPort <= 0 && opts.WantJava {
				opts.JavaPort = inst.JavaPort
			}
			if opts.BedrockPort <= 0 && opts.WantBedrock {
				if isCrossPlay && inst.CrossPlay.BedrockPort > 0 {
					opts.BedrockPort = inst.CrossPlay.BedrockPort
				} else {
					opts.BedrockPort = inst.BedrockPort
				}
			}
			if strings.TrimSpace(opts.ServerName) == "" {
				opts.ServerName = inst.Name
			}
		}
	}

	if body.WantJava != nil {
		opts.WantJava = *body.WantJava
	}
	if body.WantBedrock != nil {
		opts.WantBedrock = *body.WantBedrock
	}
	if !opts.WantJava && !opts.WantBedrock {
		if opts.BedrockPort > 0 && opts.JavaPort <= 0 {
			opts.WantBedrock = true
		} else {
			opts.WantJava = true
		}
	}
	if opts.WantJava && opts.JavaPort <= 0 {
		opts.JavaPort = 25565
	}
	if opts.WantBedrock && opts.BedrockPort <= 0 {
		opts.BedrockPort = 19132
	}

	st, err := s.iroh.StartHostWithOptions(opts)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleIrohJoin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TicketOrCode         string `json:"ticketOrCode"`
		RoomCode             string `json:"roomCode"`
		Ticket               string `json:"ticket"`
		PreferredPort        int    `json:"preferredPort"`
		PreferredJavaPort    int    `json:"preferredJavaPort"`
		PreferredBedrockPort int    `json:"preferredBedrockPort"`
		WantJava             *bool  `json:"wantJava"`
		WantBedrock          *bool  `json:"wantBedrock"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	input := strings.TrimSpace(body.TicketOrCode)
	if input == "" {
		input = strings.TrimSpace(body.RoomCode)
	}
	if input == "" {
		input = strings.TrimSpace(body.Ticket)
	}
	prefJava := body.PreferredJavaPort
	if prefJava <= 0 {
		prefJava = body.PreferredPort
	}
	prefBedrock := body.PreferredBedrockPort
	if prefBedrock <= 0 {
		prefBedrock = 19132
	}
	st, err := s.iroh.StartJoinWithOptions(network.IrohJoinOptions{
		TicketOrCode:         input,
		PreferredJavaPort:    prefJava,
		PreferredBedrockPort: prefBedrock,
		WantJava:             body.WantJava,
		WantBedrock:          body.WantBedrock,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleIrohStop(w http.ResponseWriter, r *http.Request) {
	_ = s.iroh.Stop()
	writeJSON(w, http.StatusOK, s.iroh.Status())
}

func (s *Server) handleBYOVPSStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.byovps.Status())
}

func (s *Server) handleBYOVPSStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerID          string `json:"serverId"`
		VPSHost           string `json:"vpsHost"`
		ControlPort       int    `json:"controlPort"`
		Secret            string `json:"secret"`
		LocalJavaPort     int    `json:"localJavaPort"`
		LocalBedrockPort  int    `json:"localBedrockPort"`
		RemoteJavaPort    int    `json:"remoteJavaPort"`
		RemoteBedrockPort int    `json:"remoteBedrockPort"`
		WantJava          *bool  `json:"wantJava"`
		WantBedrock       *bool  `json:"wantBedrock"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	cfg := s.store.GetConfig()
	if strings.TrimSpace(body.VPSHost) == "" {
		body.VPSHost = cfg.BYOVPSHost
	}
	if body.ControlPort <= 0 {
		body.ControlPort = cfg.BYOVPSPort
	}
	if body.ControlPort <= 0 {
		body.ControlPort = 25590
	}
	if strings.TrimSpace(body.Secret) == "" {
		body.Secret = cfg.BYOVPSSecret
	}

	if body.ServerID != "" {
		if inst, err := s.store.GetInstance(body.ServerID); err == nil {
			isPureBedrock := inst.Engine == models.EngineBDS || inst.Engine == models.EnginePowerNukkitX
			if body.LocalJavaPort <= 0 && !isPureBedrock {
				body.LocalJavaPort = inst.JavaPort
			}
			if body.LocalBedrockPort <= 0 && (isPureBedrock || inst.CrossPlay.Enabled) {
				body.LocalBedrockPort = inst.BedrockPort
			}
		}
	}

	if body.WantJava != nil && !*body.WantJava {
		body.LocalJavaPort = 0
	}
	if body.WantBedrock != nil && !*body.WantBedrock {
		body.LocalBedrockPort = 0
	}
	if body.LocalJavaPort <= 0 && body.LocalBedrockPort <= 0 {
		if body.WantBedrock != nil && *body.WantBedrock {
			body.LocalBedrockPort = 19132
		} else {
			body.LocalJavaPort = 25565
		}
	}

	if strings.TrimSpace(body.VPSHost) != "" || strings.TrimSpace(body.Secret) != "" {
		_, _ = s.store.UpdateConfig(func(c *models.AppConfig) {
			if strings.TrimSpace(body.VPSHost) != "" {
				c.BYOVPSHost = strings.TrimSpace(body.VPSHost)
			}
			if body.ControlPort > 0 && body.ControlPort <= 65535 {
				c.BYOVPSPort = body.ControlPort
			}
			if strings.TrimSpace(body.Secret) != "" {
				c.BYOVPSSecret = strings.TrimSpace(body.Secret)
			}
		})
	}

	st, err := s.byovps.Start(network.VPSBridgeOptions{
		VPSHost:           body.VPSHost,
		ControlPort:       body.ControlPort,
		Secret:            body.Secret,
		LocalJavaPort:     body.LocalJavaPort,
		LocalBedrockPort:  body.LocalBedrockPort,
		RemoteJavaPort:    body.RemoteJavaPort,
		RemoteBedrockPort: body.RemoteBedrockPort,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleBYOVPSStop(w http.ResponseWriter, r *http.Request) {
	_ = s.byovps.Stop()
	writeJSON(w, http.StatusOK, s.byovps.Status())
}

func (s *Server) archiveRootAndLang() (string, string) {
	cfg := s.store.GetConfig()
	sysLang := cfg.SystemLanguage
	if sysLang != "tr" && sysLang != "en" {
		sysLang = cfg.Language
	}
	root := cfg.ArchiveDir
	if root == "" {
		root = config.DefaultArchiveDir()
	}
	return root, sysLang
}

func (s *Server) mirrorFileToArchive(category, filename, srcPath string) {
	root, sysLang := s.archiveRootAndLang()
	go func() {
		_, _ = portable.MirrorFileToArchive(root, sysLang, category, filename, srcPath)
	}()
}

func (s *Server) mirrorBytesToArchive(category, filename string, data []byte) {
	if len(data) == 0 {
		return
	}
	cp := append([]byte(nil), data...)
	root, sysLang := s.archiveRootAndLang()
	go func() {
		_, _ = portable.MirrorBytesToArchive(root, sysLang, category, filename, cp)
	}()
}

func (s *Server) mirrorInstalledAddonNames(inst models.ServerInstance, names []string) {
	if len(names) == 0 {
		return
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		if clean := strings.TrimSpace(n); clean != "" {
			want[strings.ToLower(clean)] = true
		}
	}
	if len(want) == 0 {
		return
	}
	list, err := addons.ListInstalledAddons(inst)
	if err != nil {
		return
	}
	for _, item := range list {
		if want[strings.ToLower(item.Name)] && item.Path != "" {
			if fi, stErr := os.Stat(item.Path); stErr == nil && !fi.IsDir() {
				s.mirrorFileToArchive("mods", item.Name, item.Path)
			}
		}
	}
}

func (s *Server) handleArchiveInfo(w http.ResponseWriter, r *http.Request) {
	root, sysLang := s.archiveRootAndLang()
	dirs, err := config.EnsureArchiveSubdirs(root, sysLang)
	if err != nil {
		dirs = config.ResolveArchiveSubdirs(root, sysLang)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"systemLanguage": sysLang,
		"platformMode":   engine.DetectPlatformMode(),
		"dirs":           dirs,
	})
}

func (s *Server) handleOpenArchive(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Category string `json:"category"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	root, sysLang := s.archiveRootAndLang()
	targetDir, err := portable.ResolveCategoryDir(root, sysLang, body.Category)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := portable.OpenFolderInOS(targetDir); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"opened": true,
		"path":   targetDir,
	})
}

func (s *Server) handleExportPackage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inst, err := s.store.GetInstance(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var body struct {
		Type      string `json:"type"` // "slsf", "slwp", "sltp"
		WorldName string `json:"worldName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pkgType := portable.PackageType(strings.ToLower(strings.TrimSpace(body.Type)))
	if pkgType == "" {
		pkgType = portable.PackageSLSF
	}
	if (pkgType == portable.PackageSLSF || pkgType == portable.PackageSLWP) && s.manager.IsRunning(id) {
		writeError(w, http.StatusConflict, "tam sunucu (.slsf) veya dunya (.slwp) disa aktarmadan once sunucuyu durdurun")
		return
	}
	job, err := s.portable.StartExport(inst, pkgType, body.WorldName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleImportPackage(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "gecersiz dosya yukleme istegi (multipart gerekli)")
		return
	}

	var targetServerID, customName, adaptEngine string
	var tempPath, origFilename string
	buf := make([]byte, 64*1024)

	cleanupTempOnErr := func() {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
	}

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			cleanupTempOnErr()
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		name := part.FormName()
		if name == "file" {
			origFilename = part.FileName()
			tmp, tErr := os.CreateTemp("", "sekailab-import-*.zip")
			if tErr != nil {
				_ = part.Close()
				cleanupTempOnErr()
				writeError(w, http.StatusInternalServerError, tErr.Error())
				return
			}
			_, cErr := io.CopyBuffer(tmp, part, buf)
			clErr := tmp.Close()
			_ = part.Close()
			if cErr != nil || clErr != nil {
				_ = os.Remove(tmp.Name())
				if cErr != nil {
					writeError(w, http.StatusBadRequest, cErr.Error())
				} else {
					writeError(w, http.StatusInternalServerError, clErr.Error())
				}
				return
			}
			tempPath = tmp.Name()
		} else {
			rawVal, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			val := strings.TrimSpace(string(rawVal))
			switch name {
			case "targetServerId":
				targetServerID = val
			case "name":
				customName = val
			case "adaptEngine":
				adaptEngine = val
			}
		}
	}

	if tempPath == "" {
		writeError(w, http.StatusBadRequest, "paket dosyasi secilmedi")
		return
	}
	if targetServerID != "" && s.manager.IsRunning(targetServerID) {
		cleanupTempOnErr()
		writeError(w, http.StatusConflict, "dunya (.slwp) veya sablon (.sltp) ice aktarmadan once hedef sunucuyu durdurun")
		return
	}

	job, err := s.portable.StartImportFromTempFile(
		tempPath,
		origFilename,
		targetServerID,
		customName,
		adaptEngine,
		engine.DetectPlatformMode(),
	)
	if err != nil {
		cleanupTempOnErr()
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleGetPackageJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobId")
	job, ok := s.portable.GetJob(jobID)
	if !ok {
		writeError(w, http.StatusNotFound, "islem bulunamadi")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDownloadPackageJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobId")
	job, ok := s.portable.GetJob(jobID)
	if !ok {
		writeError(w, http.StatusNotFound, "islem bulunamadi")
		return
	}
	if !job.Done || job.Error != "" || job.OutputPath == "" {
		writeError(w, http.StatusConflict, "paket henuz hazir degil")
		return
	}
	f, err := os.Open(job.OutputPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "paket dosyasi bulunamadi")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dlName := portable.SanitizeFilename(job.Filename)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, dlName))
	http.ServeContent(w, r, dlName, stat.ModTime(), f)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
