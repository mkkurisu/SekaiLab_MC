package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/api"
	"github.com/mkkurisu/sekailab-mc/internal/engine"
	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/network"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
	"github.com/mkkurisu/sekailab-mc/web"
)

func main() {
	portFlag := flag.Int("port", 0, "HTTP/WebSocket API port (default 25580)")
	hostFlag := flag.String("host", "", "Bind host (e.g. 127.0.0.1 or 0.0.0.0)")
	dataDirFlag := flag.String("data-dir", "", "Writable data directory path")
	relayFlag := flag.Bool("relay", false, "Run as standalone BYO VPS QUIC reverse-tunnel relay server")
	relayPortFlag := flag.Int("relay-port", 25590, "BYO VPS QUIC control UDP port")
	relaySecretFlag := flag.String("relay-secret", "", "Shared secret for BYO VPS relay (or SEKAILAB_RELAY_SECRET env)")
	relayJavaPortFlag := flag.Int("relay-java-port", 25565, "Public TCP port for Minecraft Java players (0 disables)")
	relayBedrockPortFlag := flag.Int("relay-bedrock-port", 19132, "Public UDP port for Minecraft Bedrock players (0 disables)")
	relayBindFlag := flag.String("relay-bind", "0.0.0.0", "Bind host for BYO VPS public ports")
	flag.Parse()

	network.InitTLSRootCAs()
	network.InitDNSResolver()

	if *relayFlag {
		secret := strings.TrimSpace(*relaySecretFlag)
		if secret == "" {
			secret = strings.TrimSpace(os.Getenv("SEKAILAB_RELAY_SECRET"))
		}
		if secret == "" {
			log.Fatal("--relay requires --relay-secret or SEKAILAB_RELAY_SECRET")
		}
		sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stopSig()
		fmt.Printf("SekaiLab MC BYO VPS Relay listening on %s:%d (Java TCP:%d Bedrock UDP:%d)\n",
			*relayBindFlag, *relayPortFlag, *relayJavaPortFlag, *relayBedrockPortFlag)
		if err := network.RunVPSRelayServer(sigCtx, network.VPSRelayServerOpts{
			BindHost:    *relayBindFlag,
			ControlPort: *relayPortFlag,
			Secret:      secret,
			JavaPort:    *relayJavaPortFlag,
			BedrockPort: *relayBedrockPortFlag,
		}); err != nil {
			log.Fatalf("BYO VPS relay failed: %v", err)
		}
		return
	}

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
