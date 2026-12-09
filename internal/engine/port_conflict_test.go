package engine

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/mkkurisu/sekailab-mc/internal/models"
	"github.com/mkkurisu/sekailab-mc/internal/storage"
)

func TestCreateServerAutoAllocatesFreePorts(t *testing.T) {
	t.Setenv("SEKAILAB_ARCHIVE_DIR", t.TempDir())
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	mgr := NewManager(store)

	s1, err := mgr.CreateServer(models.ServerInstance{
		Name:   "Server-1",
		Engine: models.EnginePaper,
	})
	if err != nil {
		t.Fatalf("CreateServer 1 failed: %v", err)
	}
	if s1.JavaPort != 25565 || s1.BedrockPort != 19132 || s1.CrossPlay.BedrockPort != 19132 {
		t.Fatalf("unexpected s1 ports: java=%d bedrock=%d cp=%d", s1.JavaPort, s1.BedrockPort, s1.CrossPlay.BedrockPort)
	}

	s2, err := mgr.CreateServer(models.ServerInstance{
		Name:      "Server-2",
		Engine:    models.EnginePaper,
		CrossPlay: models.CrossPlayConfig{Enabled: true},
	})
	if err != nil {
		t.Fatalf("CreateServer 2 failed: %v", err)
	}
	if s2.JavaPort != 25566 || s2.BedrockPort != 19133 || s2.CrossPlay.BedrockPort != 19133 {
		t.Fatalf("unexpected s2 ports: java=%d bedrock=%d cp=%d", s2.JavaPort, s2.BedrockPort, s2.CrossPlay.BedrockPort)
	}

	s3, err := mgr.CreateServer(models.ServerInstance{
		Name:   "Server-3",
		Engine: models.EngineFabric,
	})
	if err != nil {
		t.Fatalf("CreateServer 3 failed: %v", err)
	}
	if s3.JavaPort != 25567 || s3.BedrockPort != 19134 || s3.CrossPlay.BedrockPort != 19134 {
		t.Fatalf("unexpected s3 ports: java=%d bedrock=%d cp=%d", s3.JavaPort, s3.BedrockPort, s3.CrossPlay.BedrockPort)
	}

	// Explicit non-colliding custom Java port is preserved
	s4, err := mgr.CreateServer(models.ServerInstance{
		Name:     "Server-4",
		Engine:   models.EngineVanilla,
		JavaPort: 25599,
	})
	if err != nil {
		t.Fatalf("CreateServer 4 failed: %v", err)
	}
	if s4.JavaPort != 25599 {
		t.Fatalf("expected custom Java port 25599 preserved, got %d", s4.JavaPort)
	}

	// Explicit colliding port auto-bumps to next free port (25568)
	s5, err := mgr.CreateServer(models.ServerInstance{
		Name:     "Server-5",
		Engine:   models.EnginePaper,
		JavaPort: 25565,
	})
	if err != nil {
		t.Fatalf("CreateServer 5 failed: %v", err)
	}
	if s5.JavaPort != 25568 {
		t.Fatalf("expected colliding port 25565 bumped to 25568, got %d", s5.JavaPort)
	}
}

func TestStartAbortsOnPortConflict(t *testing.T) {
	t.Setenv("SEKAILAB_ARCHIVE_DIR", t.TempDir())
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	mgr := NewManager(store)

	// 1. Host TCP bind conflict
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen tcp4 failed: %v", err)
	}
	defer ln.Close()
	tcpPort := ln.Addr().(*net.TCPAddr).Port

	srvTCP, err := mgr.CreateServer(models.ServerInstance{
		Name:         "TCP-Bound-Server",
		Engine:       models.EnginePaper,
		JavaPort:     tcpPort,
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatalf("CreateServer tcp failed: %v", err)
	}
	err = mgr.Start(srvTCP.ID)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d", tcpPort)) {
		t.Fatalf("expected port conflict error mentioning %d, got: %v", tcpPort, err)
	}

	// 2. Host UDP bind conflict
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.ListenPacket udp4 failed: %v", err)
	}
	defer pc.Close()
	udpPort := pc.LocalAddr().(*net.UDPAddr).Port

	srvUDP, err := mgr.CreateServer(models.ServerInstance{
		Name:        "UDP-Bound-Server",
		Engine:      models.EnginePowerNukkitX,
		BedrockPort: udpPort,
	})
	if err != nil {
		t.Fatalf("CreateServer udp failed: %v", err)
	}
	err = mgr.Start(srvUDP.ID)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d", udpPort)) {
		t.Fatalf("expected UDP port conflict error mentioning %d, got: %v", udpPort, err)
	}

	// 3. Running managed instance conflict
	srvA, err := mgr.CreateServer(models.ServerInstance{
		Name:         "AlphaServer",
		Engine:       models.EnginePaper,
		JavaPort:     26501,
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatalf("CreateServer srvA failed: %v", err)
	}
	srvB, err := mgr.CreateServer(models.ServerInstance{
		Name:         "BetaServer",
		Engine:       models.EngineFabric,
		JavaPort:     26502,
		EULAAccepted: true,
	})
	if err != nil {
		t.Fatalf("CreateServer srvB failed: %v", err)
	}
	// Force same port on srvB via store to simulate pre-existing colliding config
	srvB.JavaPort = srvA.JavaPort
	if err := store.SaveInstance(srvB); err != nil {
		t.Fatalf("SaveInstance srvB failed: %v", err)
	}
	mgr.mu.Lock()
	mgr.procs[srvA.ID] = &runningProc{}
	mgr.mu.Unlock()
	t.Cleanup(func() {
		mgr.mu.Lock()
		delete(mgr.procs, srvA.ID)
		mgr.mu.Unlock()
	})

	err = mgr.Start(srvB.ID)
	if err == nil {
		t.Fatalf("expected conflict error when srvA is running on port %d", srvA.JavaPort)
	}
	msg := err.Error()
	if !strings.Contains(msg, fmt.Sprintf("%d", srvA.JavaPort)) || !strings.Contains(msg, srvA.Name) {
		t.Fatalf("expected error naming port %d and server %q, got: %v", srvA.JavaPort, srvA.Name, err)
	}
}
