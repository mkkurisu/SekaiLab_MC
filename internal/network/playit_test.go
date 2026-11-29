package network

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

func TestParsePlayitOutputLine(t *testing.T) {
	var st models.TunnelState
	ParsePlayitOutputLine("\x1b[32mhttps://playit.gg/claim/5c9953786b\x1b[0m", &st)
	if st.ClaimURL != "https://playit.gg/claim/5c9953786b" || st.ClaimCode != "5c9953786b" {
		t.Fatalf("unexpected ClaimURL/ClaimCode: %q / %q", st.ClaimURL, st.ClaimCode)
	}
	if len(st.Addresses) != 0 || st.JavaAddress != "" {
		t.Fatalf("claim URL should not be treated as tunnel address: %+v", st)
	}

	ParsePlayitOutputLine("Connecting to api.playit.gg and https://playit.gg/account/agents", &st)
	if len(st.Addresses) != 0 {
		t.Fatalf("api.playit.gg/account URL should be ignored, got: %v", st.Addresses)
	}

	ParsePlayitOutputLine(`2026-11-22 INFO playitd::daemon: playit connected; tunnels loaded agent_id=112fcdb0-eefb-4abd-ba61-48ab72afd9e4 tunnel_count=1 pending_tunnel_count=0 disabled_tunnel_count=1 account_status="email_not_verified"`, &st)
	if st.DashboardURL != "https://playit.gg/account/agents/112fcdb0-eefb-4abd-ba61-48ab72afd9e4" {
		t.Fatalf("unexpected DashboardURL: %q", st.DashboardURL)
	}
	if st.AccountStatus != "email_not_verified" || st.DisabledTunnels != 1 {
		t.Fatalf("unexpected v2 account status / disabled count: %+v", st)
	}

	ParsePlayitOutputLine("Java tunnel active: sekai-smp.joinmc.link => 127.0.0.1:25565", &st)
	if st.JavaAddress != "sekai-smp.joinmc.link" {
		t.Fatalf("unexpected JavaAddress: %q", st.JavaAddress)
	}
	ParsePlayitOutputLine("Bedrock UDP tunnel: bedrock-hub.at.ply.gg:19132 => 127.0.0.1:19132", &st)
	if st.BedrockAddress != "bedrock-hub.at.ply.gg:19132" {
		t.Fatalf("unexpected BedrockAddress: %q", st.BedrockAddress)
	}
}

func TestExtractClaimSecretKey(t *testing.T) {
	if got := extractClaimSecretKey("abcdef0123456789\n"); got != "abcdef0123456789" {
		t.Fatalf("unexpected key: %q", got)
	}
	if got := extractClaimSecretKey("secret_key = \"xyz_secret_123\"\n"); got != "xyz_secret_123" {
		t.Fatalf("unexpected key from toml line: %q", got)
	}
}

func TestParsePlayitSetupInput(t *testing.T) {
	hexKey := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	kind, val, err := parsePlayitSetupInput("  " + hexKey + " ")
	if err != nil || kind != "secret_key" || val != hexKey {
		t.Fatalf("expected secret_key for 64-char hex, got kind=%q val=%q err=%v", kind, val, err)
	}

	kind, val, err = parsePlayitSetupInput(`secret_key = "my_secret_value_1234"`)
	if err != nil || kind != "secret_key" || val != "my_secret_value_1234" {
		t.Fatalf("expected secret_key from TOML, got kind=%q val=%q err=%v", kind, val, err)
	}

	kind, val, err = parsePlayitSetupInput("SECRET_KEY=env_secret_value_5678")
	if err != nil || kind != "secret_key" || val != "env_secret_value_5678" {
		t.Fatalf("expected secret_key from env assignment, got kind=%q val=%q err=%v", kind, val, err)
	}

	kind, val, err = parsePlayitSetupInput("https://playit.gg/claim/5c9953786b")
	if err != nil || kind != "claim_code" || val != "5c9953786b" {
		t.Fatalf("expected claim_code from URL, got kind=%q val=%q err=%v", kind, val, err)
	}

	kind, val, err = parsePlayitSetupInput("5c9953786b")
	if err != nil || kind != "claim_code" || val != "5c9953786b" {
		t.Fatalf("expected claim_code from bare code, got kind=%q val=%q err=%v", kind, val, err)
	}

	if _, _, err := parsePlayitSetupInput("   "); err == nil {
		t.Fatal("expected error for blank setup input")
	}
	if _, _, err := parsePlayitSetupInput("hello world invalid"); err == nil {
		t.Fatal("expected error for spaced invalid setup input")
	}
}

func TestPlayitStartClaimFlowNoDeadlock(t *testing.T) {
	tmp := t.TempDir()
	fakeSrc := filepath.Join(tmp, "fake_playit.go")
	fakeCode := `package main
import (
	"fmt"
	"os"
	"time"
)
func main() {
	if len(os.Args) >= 3 && os.Args[1] == "claim" {
		switch os.Args[2] {
		case "generate":
			fmt.Println("deadlock123")
			return
		case "url":
			fmt.Println("https://playit.gg/claim/deadlock123")
			return
		case "exchange":
			time.Sleep(2 * time.Second)
			os.Exit(1)
		}
	}
}
`
	if err := os.WriteFile(fakeSrc, []byte(fakeCode), 0o644); err != nil {
		t.Fatal(err)
	}

	binName := "playit-cli"
	if runtime.GOOS == "windows" {
		binName = "playit.exe"
	}
	cliDest := filepath.Join(tmp, binName)
	buildCmd := exec.Command("go", "build", "-o", cliDest, fakeSrc)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to compile fake playit binary: %v (%s)", err, string(out))
	}
	if runtime.GOOS != "windows" {
		raw, err := os.ReadFile(cliDest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "playitd"), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	pm := NewPlayitManager(tmp, tmp)

	type res struct {
		st  models.TunnelState
		err error
	}
	ch := make(chan res, 1)
	go func() {
		st, err := pm.StartClaimFlow(context.Background())
		ch <- res{st: st, err: err}
	}()

	var got res
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("StartClaimFlow deadlocked on pm.mu")
	}
	if got.err != nil {
		t.Fatalf("StartClaimFlow returned error: %v", got.err)
	}
	if got.st.ClaimCode != "deadlock123" || got.st.ClaimURL != "https://playit.gg/claim/deadlock123" {
		t.Fatalf("unexpected claim state: %+v", got.st)
	}

	statusCh := make(chan models.TunnelState, 1)
	go func() {
		statusCh <- pm.Status()
	}()
	select {
	case stNow := <-statusCh:
		if stNow.ClaimCode != "deadlock123" {
			t.Fatalf("unexpected Status ClaimCode: %+v", stNow)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Status blocked after StartClaimFlow returned")
	}

	_ = pm.Stop()
}
