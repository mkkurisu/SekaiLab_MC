package main

import (
	"context"
	"log"
	"os"
	"sync"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/api"
	"github.com/FutureGadgetLab/sekailab-mc/internal/engine"
	"github.com/FutureGadgetLab/sekailab-mc/internal/network"
	"github.com/FutureGadgetLab/sekailab-mc/internal/storage"
	"github.com/FutureGadgetLab/sekailab-mc/web"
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
