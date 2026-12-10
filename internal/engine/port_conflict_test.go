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
	if s3.JavaPort != 25567 || s3.BedrockPort != 19135 || s3.CrossPlay.BedrockPort != 19135 {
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

func TestCrossPlayNetherNetPortReservationAndConflicts(t *testing.T) {
	t.Setenv("SEKAILAB_ARCHIVE_DIR", t.TempDir())
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	mgr := NewManager(store)

	// 1. Consecutive Cross-Play servers must reserve both BedrockPort (RakNet) and BedrockPort+1 (NetherNet).
	cp1, err := mgr.CreateServer(models.ServerInstance{
		Name:      "CrossPlay-1",
		Engine:    models.EnginePaper,
		CrossPlay: models.CrossPlayConfig{Enabled: true},
	})
	if err != nil {
		t.Fatalf("CreateServer cp1 failed: %v", err)
	}
	if cp1.BedrockPort != 19132 || cp1.CrossPlay.BedrockPort != 19132 {
		t.Fatalf("expected cp1 BedrockPort=19132, got %d/%d", cp1.BedrockPort, cp1.CrossPlay.BedrockPort)
	}

	cp2, err := mgr.CreateServer(models.ServerInstance{
		Name:      "CrossPlay-2",
		Engine:    models.EnginePurpur,
		CrossPlay: models.CrossPlayConfig{Enabled: true},
	})
	if err != nil {
		t.Fatalf("CreateServer cp2 failed: %v", err)
	}
	if cp2.BedrockPort != 19134 || cp2.CrossPlay.BedrockPort != 19134 {
		t.Fatalf("expected cp2 BedrockPort=19134 (skipping cp1 NetherNet 19133), got %d/%d", cp2.BedrockPort, cp2.CrossPlay.BedrockPort)
	}

	cp3, err := mgr.CreateServer(models.ServerInstance{
		Name:      "CrossPlay-3",
		Engine:    models.EngineFabric,
		CrossPlay: models.CrossPlayConfig{Enabled: true},
	})
	if err != nil {
		t.Fatalf("CreateServer cp3 failed: %v", err)
	}
	if cp3.BedrockPort != 19136 || cp3.CrossPlay.BedrockPort != 19136 {
		t.Fatalf("expected cp3 BedrockPort=19136 (skipping cp2 NetherNet 19135), got %d/%d", cp3.BedrockPort, cp3.CrossPlay.BedrockPort)
	}

	// 2. Cross-Play server requesting a port whose +1 is already occupied steps past the collision.
	_, err = mgr.CreateServer(models.ServerInstance{
		Name:        "Bedrock-Blocker",
		Engine:      models.EnginePowerNukkitX,
		BedrockPort: 19201,
	})
	if err != nil {
		t.Fatalf("CreateServer Bedrock-Blocker failed: %v", err)
	}
	cpStepped, err := mgr.CreateServer(models.ServerInstance{
		Name:      "CrossPlay-Stepped",
		Engine:    models.EnginePaper,
		CrossPlay: models.CrossPlayConfig{Enabled: true, BedrockPort: 19200},
	})
	if err != nil {
		t.Fatalf("CreateServer cpStepped failed: %v", err)
	}
	if cpStepped.BedrockPort != 19202 || cpStepped.CrossPlay.BedrockPort != 19202 {
		t.Fatalf("expected cpStepped bumped from 19200 (19201 busy) to 19202, got %d/%d", cpStepped.BedrockPort, cpStepped.CrossPlay.BedrockPort)
	}

	// 3. Running Cross-Play instance on 27100 reserves NetherNet 27101; starting a server on 27101 must abort.
	cpRun, err := mgr.CreateServer(models.ServerInstance{
		Name:         "CrossPlay-Running",
		Engine:       models.EnginePaper,
		JavaPort:     27110,
		EULAAccepted: true,
		CrossPlay:    models.CrossPlayConfig{Enabled: true, BedrockPort: 27100},
	})
	if err != nil {
		t.Fatalf("CreateServer cpRun failed: %v", err)
	}
	pnxCollide, err := mgr.CreateServer(models.ServerInstance{
		Name:        "PNX-Collider",
		Engine:      models.EnginePowerNukkitX,
		BedrockPort: 27102,
	})
	if err != nil {
		t.Fatalf("CreateServer pnxCollide failed: %v", err)
	}
	pnxCollide.BedrockPort = 27101
	if err := store.SaveInstance(pnxCollide); err != nil {
		t.Fatalf("SaveInstance pnxCollide failed: %v", err)
	}

	mgr.mu.Lock()
	mgr.procs[cpRun.ID] = &runningProc{}
	mgr.mu.Unlock()
	t.Cleanup(func() {
		mgr.mu.Lock()
		delete(mgr.procs, cpRun.ID)
		mgr.mu.Unlock()
	})

	err = mgr.Start(pnxCollide.ID)
	if err == nil || !strings.Contains(err.Error(), "27101") || !strings.Contains(err.Error(), cpRun.Name) {
		t.Fatalf("expected Start to abort on NetherNet UDP 27101 collision with %q, got: %v", cpRun.Name, err)
	}

	// 4. Host UDP socket bound on BedrockPort+1 aborts Cross-Play Start().
	var freeBase int
	var heldWebrtcPC net.PacketConn
	for attempt := 0; attempt < 20; attempt++ {
		pc1, e1 := net.ListenPacket("udp4", "127.0.0.1:0")
		if e1 != nil {
			continue
		}
		p := pc1.LocalAddr().(*net.UDPAddr).Port
		_ = pc1.Close()
		if p >= 65534 {
			continue
		}
		if probeUDPPortFree(p) != nil {
			continue
		}
		pc2, e2 := net.ListenPacket("udp4", fmt.Sprintf("127.0.0.1:%d", p+1))
		if e2 != nil {
			continue
		}
		freeBase = p
		heldWebrtcPC = pc2
		break
	}
	if heldWebrtcPC == nil {
		t.Fatal("failed to allocate free consecutive UDP port pair for test")
	}
	defer heldWebrtcPC.Close()

	cpHostBusy, err := mgr.CreateServer(models.ServerInstance{
		Name:         "CrossPlay-HostBusy",
		Engine:       models.EnginePaper,
		JavaPort:     27120,
		EULAAccepted: true,
		CrossPlay:    models.CrossPlayConfig{Enabled: true, BedrockPort: freeBase},
	})
	if err != nil {
		t.Fatalf("CreateServer cpHostBusy failed: %v", err)
	}
	err = mgr.Start(cpHostBusy.ID)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d", freeBase+1)) {
		t.Fatalf("expected Start to abort when host UDP %d (NetherNet) is bound, got: %v", freeBase+1, err)
	}
}
