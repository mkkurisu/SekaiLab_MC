package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/api"
	"github.com/FutureGadgetLab/sekailab-mc/internal/engine"
	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
	"github.com/FutureGadgetLab/sekailab-mc/internal/network"
	"github.com/FutureGadgetLab/sekailab-mc/internal/storage"
	"github.com/FutureGadgetLab/sekailab-mc/web"
)

func main() {
	portFlag := flag.Int("port", 0, "HTTP/WebSocket API port (default 25580)")
	hostFlag := flag.String("host", "", "Bind host (e.g. 127.0.0.1 or 0.0.0.0)")
	dataDirFlag := flag.String("data-dir", "", "Writable data directory path")
	flag.Parse()

	network.InitTLSRootCAs()
	network.InitDNSResolver()

	store, err := storage.NewStore(*dataDirFlag)
	if err != nil {
		log.Fatalf("store init failed: %v", err)
	}
	if *portFlag > 0 || *hostFlag != "" {
		_, _ = store.UpdateConfig(func(cfg *models.AppConfig) {
			if *portFlag > 0 {
				cfg.APIPort = *portFlag
			}
			if *hostFlag != "" {
				cfg.BindAddress = *hostFlag
				cfg.RemoteEnabled = (*hostFlag == "0.0.0.0")
			}
		})
	}

	mgr := engine.NewManager(store)
	playit := network.NewPlayitManager(store.DataDir(), store.BinDir())
	srv := api.NewServer(store, mgr, playit, web.SubFS())

	if err := srv.StartListening(); err != nil {
		log.Fatalf("listen failed: %v", err)
	}

	cfg := store.GetConfig()
	fmt.Printf("SekaiLab MC Daemon running at http://%s:%d (data: %s)\n", cfg.BindAddress, cfg.APIPort, store.DataDir())

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	fmt.Println("Shutting down SekaiLab MC...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		mgr.StopAll()
	}()
	go func() {
		defer wg.Done()
		_ = playit.Stop()
	}()
	go func() {
		defer wg.Done()
		_ = srv.Shutdown(ctx)
	}()
	wg.Wait()
}
