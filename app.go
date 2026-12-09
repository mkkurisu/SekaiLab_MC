package main

import (
	"context"
	"encoding/base64"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/api"
	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/network"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
	"github.com/mkkurisu/sekailab-mc/web"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx          context.Context
	store        *storage.Store
	manager      *engine.Manager
	playit       *network.PlayitManager
	apiSrv       *api.Server
	shutdownOnce sync.Once
	watchdogOnce sync.Once
}

func NewApp(store *storage.Store, manager *engine.Manager, playit *network.PlayitManager, apiSrv *api.Server) *App {
	return &App{
		store:   store,
		manager: manager,
		playit:  playit,
		apiSrv:  apiSrv,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if err := a.apiSrv.StartListening(); err != nil {
		log.Printf("SekaiLab MC API listener error: %v", err)
	}
}

func (a *App) armExitWatchdog(timeout time.Duration) {
	a.watchdogOnce.Do(func() {
		time.AfterFunc(timeout, func() {
			os.Exit(0)
		})
	})
}

func (a *App) beforeClose(_ context.Context) bool {
	a.armExitWatchdog(12 * time.Second)
	return false
}

func (a *App) shutdown(_ context.Context) {
	a.armExitWatchdog(12 * time.Second)
	a.shutdownOnce.Do(func() {
		shutdownRuntimeServices(a.manager, a.playit, a.apiSrv)
	})
}

func shutdownRuntimeServices(mgr *engine.Manager, playit *network.PlayitManager, apiSrv *api.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if mgr != nil {
			mgr.StopAll()
		}
	}()
	go func() {
		defer wg.Done()
		if playit != nil {
			_ = playit.Stop()
		}
	}()
	go func() {
		defer wg.Done()
		if apiSrv != nil {
			_ = apiSrv.Shutdown(ctx)
		}
	}()
	wg.Wait()
}

// GetAPIBaseURL returns the live localhost API base URL to the Wails frontend.
func (a *App) GetAPIBaseURL() string {
	if a.apiSrv != nil {
		return a.apiSrv.ActualURL()
	}
	return "http://127.0.0.1:25580"
}

// OpenExternalURL opens an http/https URL in the user's default system browser.
func (a *App) OpenExternalURL(url string) {
	if a.ctx == nil {
		return
	}
	clean := strings.TrimSpace(url)
	if !strings.HasPrefix(clean, "https://") && !strings.HasPrefix(clean, "http://") {
		return
	}
	wailsRuntime.BrowserOpenURL(a.ctx, clean)
}

// SaveImageFile opens a native OS Save dialog and writes decoded PNG bytes to disk.
func (a *App) SaveImageFile(filename, base64Data string) (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	cleanName := strings.Map(func(r rune) rune {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|', '\r', '\n':
			return '_'
		default:
			return r
		}
	}, strings.TrimSpace(filepath.Base(filename)))
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		cleanName = "sekailab-image.png"
	}

	rawB64 := strings.TrimSpace(base64Data)
	if idx := strings.Index(rawB64, ","); idx >= 0 && strings.HasPrefix(strings.ToLower(rawB64[:idx]), "data:") {
		rawB64 = rawB64[idx+1:]
	}
	data, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil {
		return "", err
	}

	destPath, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		DefaultFilename: cleanName,
		Title:           "Save Image / Görseli Kaydet",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "PNG / Image (*.png)", Pattern: "*.png;*.jpg;*.jpeg;*.webp"},
		},
	})
	if err != nil || strings.TrimSpace(destPath) == "" {
		return "", err
	}
	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return "", err
	}
	return destPath, nil
}

func createRuntimeServices(dataDir string) (*storage.Store, *engine.Manager, *network.PlayitManager, *api.Server, error) {
	network.InitTLSRootCAs()
	network.InitDNSResolver()
	store, err := storage.NewStore(dataDir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := api.NewServer(store, mgr, playit, web.SubFS())
	return store, mgr, playit, srv, nil
}
