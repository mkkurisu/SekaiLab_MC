package network

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParsePortwarpLoginAndAddresses(t *testing.T) {
	pm := NewPortwarpManager(t.TempDir(), t.TempDir())
	pm.mu.Lock()
	pm.state.LoggingIn = true

	loginLines := []string{
		"\x1b[36mSign in to Portwarp\x1b[0m",
		"1. Open this URL in your browser:",
		"   https://portwarp.com/device",
		"2. Enter this code:",
		"      75HZ-UNQH",
		"Checking https://client-api.portwarp.com/api/versions",
	}
	for _, l := range loginLines {
		pm.parsePortwarpLineLocked(l, true)
	}
	if pm.state.LoginURL != "https://portwarp.com/device" {
		t.Fatalf("unexpected LoginURL: %q", pm.state.LoginURL)
	}
	if pm.state.LoginCode != "75HZ-UNQH" {
		t.Fatalf("unexpected LoginCode: %q", pm.state.LoginCode)
	}
	if len(pm.state.Addresses) != 0 {
		t.Fatalf("expected client-api.portwarp.com to be ignored, got %v", pm.state.Addresses)
	}

	pm.parsePortwarpLineLocked("TCP  Minecraft Java   myjava.pwrp.cc:13881 -> localhost:25565", false)
	pm.parsePortwarpLineLocked("UDP  Minecraft Bedrock mybed.pwrp.cc:19145 -> 127.0.0.1:19132", false)
	if pm.state.JavaAddress != "myjava.pwrp.cc:13881" {
		t.Fatalf("expected JavaAddress myjava.pwrp.cc:13881, got %q", pm.state.JavaAddress)
	}
	if pm.state.BedrockAddress != "mybed.pwrp.cc:19145" {
		t.Fatalf("expected BedrockAddress mybed.pwrp.cc:19145, got %q", pm.state.BedrockAddress)
	}

	pm.parsePortwarpLineLocked("Error: no enabled tunnels found in workspace", false)
	if !strings.Contains(pm.state.LastError, "aktif tunel bulunamadi") {
		t.Fatalf("expected helpful no-tunnels error, got %q", pm.state.LastError)
	}
	pm.mu.Unlock()
}

func TestParsePortwarpStatusAndTunnels(t *testing.T) {
	unauth := "\x1b[31mNot logged in\x1b[0m\nRun: pwrp login\n"
	ok, acct := parsePortwarpStatusOutput(unauth)
	if ok || acct != "" {
		t.Fatalf("expected unauth, got ok=%v acct=%q", ok, acct)
	}

	auth := "  Logged in as mkkurisu@example.com\n  Workspace: Personal\n"
	ok, acct = parsePortwarpStatusOutput(auth)
	if !ok || acct != "mkkurisu@example.com" {
		t.Fatalf("expected mkkurisu@example.com, got ok=%v acct=%q", ok, acct)
	}

	tunnelsOut := `
ID        NAME              PROTO  PUBLIC                     LOCAL
6fc2dc65  Minecraft Java    TCP    mc-java.pwrp.cc:24100      127.0.0.1:25565
a91b22cc  Bedrock CrossPlay UDP    mc-bed.pwrp.cc:24101       127.0.0.1:19132
`
	psOut := `6fc2dc65  online  mc-java.pwrp.cc:24100`
	tunnels, addrs, javaAddr, bedrockAddr, running := parsePortwarpTunnelsOutput(tunnelsOut, psOut)
	if !running {
		t.Fatal("expected running=true from psOut")
	}
	if len(tunnels) != 2 {
		t.Fatalf("expected 2 tunnels, got %d: %+v", len(tunnels), tunnels)
	}
	if javaAddr != "mc-java.pwrp.cc:24100" {
		t.Fatalf("expected javaAddr mc-java.pwrp.cc:24100, got %q", javaAddr)
	}
	if bedrockAddr != "mc-bed.pwrp.cc:24101" {
		t.Fatalf("expected bedrockAddr mc-bed.pwrp.cc:24101, got %q", bedrockAddr)
	}
	if len(addrs) != 2 {
		t.Fatalf("expected 2 addresses, got %v", addrs)
	}
}

func TestExtractPortwarpZipAndTarGzAndChecksum(t *testing.T) {
	tmp := t.TempDir()
	payload := []byte("fake-pwrp-binary-v0.3.10")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	// 1. Verify zip extraction (Windows layout)
	zipPath := filepath.Join(tmp, "pwrp-0.3.10-windows-amd64.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, err := zw.Create("pwrp.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = zw.Close()
	_ = zf.Close()

	zSumRaw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zHash := sha256.Sum256(zSumRaw)
	checksums := hex.EncodeToString(zHash[:]) + "  pwrp-0.3.10-windows-amd64.zip\n"
	if err := verifySHA256FromChecksums(zipPath, "pwrp-0.3.10-windows-amd64.zip", checksums); err != nil {
		t.Fatalf("expected valid checksum to pass, got %v", err)
	}
	if err := verifySHA256FromChecksums(zipPath, "pwrp-0.3.10-windows-amd64.zip", strings.Repeat("0", 64)+"  pwrp-0.3.10-windows-amd64.zip\n"); err == nil {
		t.Fatal("expected mismatched checksum to error")
	}

	outExe := filepath.Join(tmp, "out", "pwrp.exe")
	if err := extractPortwarpBinary(zipPath, outExe, "pwrp.exe", true); err != nil {
		t.Fatalf("zip extract failed: %v", err)
	}
	gotExe, err := os.ReadFile(outExe)
	if err != nil || string(gotExe) != string(payload) {
		t.Fatalf("extracted zip mismatch: %q err=%v (expected hash %s)", string(gotExe), err, hexSum)
	}

	// 2. Verify tar.gz extraction (Linux / Android ARM64 layout)
	tgzPath := filepath.Join(tmp, "pwrp-0.3.10-linux-arm64.tar.gz")
	tf, err := os.Create(tgzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(tf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: "pwrp", Mode: 0o755, Size: int64(len(payload)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(payload)
	_ = tw.Close()
	_ = gw.Close()
	_ = tf.Close()

	outBin := filepath.Join(tmp, "out", "pwrp")
	if err := extractPortwarpBinary(tgzPath, outBin, "pwrp", false); err != nil {
		t.Fatalf("tar.gz extract failed: %v", err)
	}
	gotBin, err := os.ReadFile(outBin)
	if err != nil || string(gotBin) != string(payload) {
		t.Fatalf("extracted tar.gz mismatch: %q err=%v", string(gotBin), err)
	}
}

func TestPortwarpStopIdleIsInstant(t *testing.T) {
	binDir := t.TempDir()
	binName := "pwrp"
	if runtime.GOOS == "windows" {
		binName = "pwrp.exe"
	}
	fakeBin := filepath.Join(binDir, binName)
	if err := os.WriteFile(fakeBin, []byte("placeholder-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	pm := NewPortwarpManager(t.TempDir(), binDir)
	if !pm.Status().Installed {
		t.Fatal("expected PortWarp binary placeholder to be detected as installed")
	}

	t0 := time.Now()
	if err := pm.Stop(); err != nil {
		t.Fatalf("idle Stop returned error: %v", err)
	}
	if elapsed := time.Since(t0); elapsed >= 500*time.Millisecond {
		t.Fatalf("expected idle PortwarpManager.Stop to return instantly (<500ms), took %v", elapsed)
	}
}
