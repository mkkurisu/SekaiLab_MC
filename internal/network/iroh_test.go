package network

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

func TestMatchDPipeArchivePlatforms(t *testing.T) {
	tests := []struct {
		goos    string
		goarch  string
		wantArc string
		wantBin string
		wantZip bool
		wantErr bool
	}{
		{"windows", "amd64", "d-pipe-x86_64-pc-windows-msvc.zip", "d-pipe.exe", true, false},
		{"linux", "amd64", "d-pipe-x86_64-unknown-linux-gnu.tar.gz", "d-pipe", false, false},
		{"android", "arm64", "d-pipe-aarch64-linux-android.tar.gz", "d-pipe", false, false},
		{"windows", "arm64", "", "", false, true},
		{"linux", "arm64", "", "", false, true},
	}

	for _, tc := range tests {
		arc, bin, isZip, err := matchDPipeArchive(tc.goos, tc.goarch)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("expected error for %s/%s, got nil", tc.goos, tc.goarch)
			}
			continue
		}
		if err != nil {
			t.Fatalf("unexpected error for %s/%s: %v", tc.goos, tc.goarch, err)
		}
		if arc != tc.wantArc || bin != tc.wantBin || isZip != tc.wantZip {
			t.Fatalf("got (%s, %s, %v), want (%s, %s, %v)", arc, bin, isZip, tc.wantArc, tc.wantBin, tc.wantZip)
		}
	}
}

func TestFetchDPipeReleaseAssetPrereleaseFallback(t *testing.T) {
	wantURL := "https://example.invalid/d-pipe-x86_64-pc-windows-msvc.zip"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/latest":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		case "/releases":
			payload := []githubReleasePayload{
				{
					TagName: "v0.40.2-draft",
					Draft:   true,
					Assets: []githubReleaseAsset{
						{Name: "d-pipe-x86_64-pc-windows-msvc.zip", BrowserDownloadURL: "https://example.invalid/draft.zip"},
					},
				},
				{
					TagName:    "v0.40.2-dpipe.1-rc.2",
					Prerelease: true,
					Assets: []githubReleaseAsset{
						{Name: "d-pipe-x86_64-pc-windows-msvc.zip", BrowserDownloadURL: wantURL},
						{Name: "d-pipe-aarch64-linux-android.tar.gz", BrowserDownloadURL: "https://example.invalid/android.tar.gz"},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origLatest := dpipeLatestAPIURL
	origList := dpipeListAPIURL
	dpipeLatestAPIURL = srv.URL + "/latest"
	dpipeListAPIURL = srv.URL + "/releases"
	t.Cleanup(func() {
		dpipeLatestAPIURL = origLatest
		dpipeListAPIURL = origList
	})

	dlURL, tag, err := fetchDPipeReleaseAsset(context.Background(), "d-pipe-x86_64-pc-windows-msvc.zip")
	if err != nil {
		t.Fatalf("fetchDPipeReleaseAsset failed: %v", err)
	}
	if dlURL != wantURL || tag != "v0.40.2-dpipe.1-rc.2" {
		t.Fatalf("got (%q, %q), want (%q, %q)", dlURL, tag, wantURL, "v0.40.2-dpipe.1-rc.2")
	}
}

func TestRefreshBinaryPathPriority(t *testing.T) {
	binDir := t.TempDir()
	binName := "d-pipe"
	if runtime.GOOS == "windows" {
		binName = "d-pipe.exe"
	}

	im := NewIrohManager(binDir)
	if st := im.Status(); st.Installed {
		t.Fatalf("expected not installed in empty temp dir, got %+v", st)
	}

	localBin := filepath.Join(binDir, binName)
	if err := os.WriteFile(localBin, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}
	im.mu.Lock()
	im.refreshBinaryPathLocked()
	st := im.snapshotLocked()
	im.mu.Unlock()

	if !st.Installed || st.BinaryPath != localBin {
		t.Fatalf("expected local binary %q, got installed=%v path=%q", localBin, st.Installed, st.BinaryPath)
	}

	if runtime.GOOS != "windows" {
		nativeDir := t.TempDir()
		legacySO := filepath.Join(nativeDir, "libdumbpipe.so")
		dpipeSO := filepath.Join(nativeDir, "libdpipe.so")
		if err := os.WriteFile(legacySO, []byte("legacy"), 0o755); err != nil {
			t.Fatalf("write legacy so: %v", err)
		}
		t.Setenv("SEKAILAB_NATIVE_LIB_DIR", nativeDir)

		im.mu.Lock()
		im.refreshBinaryPathLocked()
		stLegacy := im.snapshotLocked()
		im.mu.Unlock()
		if !stLegacy.Installed || stLegacy.BinaryPath != legacySO {
			t.Fatalf("expected fallback to %q, got %q", legacySO, stLegacy.BinaryPath)
		}

		if err := os.WriteFile(dpipeSO, []byte("dpipe"), 0o755); err != nil {
			t.Fatalf("write dpipe so: %v", err)
		}
		im.mu.Lock()
		im.refreshBinaryPathLocked()
		stNew := im.snapshotLocked()
		im.mu.Unlock()
		if !stNew.Installed || stNew.BinaryPath != dpipeSO {
			t.Fatalf("expected priority %q, got %q", dpipeSO, stNew.BinaryPath)
		}
	}
}

func TestBuildDPipeHostAndJoinArgs(t *testing.T) {
	// Java-only host
	args, err := buildDPipeHostArgs(IrohHostOptions{WantJava: true, JavaPort: 25577})
	if err != nil {
		t.Fatalf("java-only host args error: %v", err)
	}
	want := []string{"listen-dual", "--tcp", "127.0.0.1:25577", "--json"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("java-only host args = %v, want %v", args, want)
	}

	// Bedrock-only host
	args, err = buildDPipeHostArgs(IrohHostOptions{WantBedrock: true, BedrockPort: 19132})
	if err != nil {
		t.Fatalf("bedrock-only host args error: %v", err)
	}
	want = []string{"listen-dual", "--udp", "127.0.0.1:19132", "--json"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("bedrock-only host args = %v, want %v", args, want)
	}

	// Cross-Play host
	args, err = buildDPipeHostArgs(IrohHostOptions{WantJava: true, WantBedrock: true, JavaPort: 25565, BedrockPort: 19134})
	if err != nil {
		t.Fatalf("cross-play host args error: %v", err)
	}
	want = []string{"listen-dual", "--tcp", "127.0.0.1:25565", "--udp", "127.0.0.1:19134", "--json"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("cross-play host args = %v, want %v", args, want)
	}

	// Join args: Java-only, Bedrock-only, Cross-Play
	ticket := "endpointtestticket0123456789abcdefghijk"
	jArgs, err := buildDPipeJoinArgs(ticket, 25566, 0, true, false)
	if err != nil {
		t.Fatalf("java-only join args error: %v", err)
	}
	want = []string{"connect-dual", ticket, "--tcp", "127.0.0.1:25566", "--json"}
	if !reflect.DeepEqual(jArgs, want) {
		t.Fatalf("java-only join args = %v, want %v", jArgs, want)
	}

	jArgs, err = buildDPipeJoinArgs(ticket, 0, 19132, false, true)
	if err != nil {
		t.Fatalf("bedrock-only join args error: %v", err)
	}
	want = []string{"connect-dual", ticket, "--udp", "127.0.0.1:19132", "--json"}
	if !reflect.DeepEqual(jArgs, want) {
		t.Fatalf("bedrock-only join args = %v, want %v", jArgs, want)
	}

	jArgs, err = buildDPipeJoinArgs(ticket, 25565, 19133, true, true)
	if err != nil {
		t.Fatalf("cross-play join args error: %v", err)
	}
	want = []string{"connect-dual", ticket, "--tcp", "127.0.0.1:25565", "--udp", "127.0.0.1:19133", "--json"}
	if !reflect.DeepEqual(jArgs, want) {
		t.Fatalf("cross-play join args = %v, want %v", jArgs, want)
	}
}

func TestApplyDPipeNDJSONEvents(t *testing.T) {
	var st models.IrohState

	evType, tok, handled := applyDPipeEvent(&st, `{"type":"ticket","ticket":"endpointabc123","endpoint_id":"ep1","short_ticket":"endpointshort"}`)
	if !handled || evType != "ticket" || tok != "endpointabc123" || st.Ticket != "endpointabc123" {
		t.Fatalf("unexpected ticket event result: evType=%q tok=%q handled=%v state=%+v", evType, tok, handled, st)
	}

	evType, _, handled = applyDPipeEvent(&st, `{"type":"listening","tcp":"127.0.0.1:25565","udp":"127.0.0.1:19132"}`)
	if !handled || evType != "listening" || st.LocalAddr != "127.0.0.1:25565" || st.LocalBedrockAddr != "127.0.0.1:19132" {
		t.Fatalf("unexpected listening event result: evType=%q handled=%v state=%+v", evType, handled, st)
	}

	evType, _, handled = applyDPipeEvent(&st, `{"type":"status","mode":"direct","peers":2,"rtt_ms":24}`)
	if !handled || evType != "status" || st.ConnectionMode != "direct" || st.Peers != 2 || st.RttMs == nil || *st.RttMs != 24 {
		t.Fatalf("unexpected status event result: state=%+v", st)
	}

	evType, _, handled = applyDPipeEvent(&st, `{"type":"reconnecting","protocol":"udp","attempt":1,"backoff_ms":500,"reason":"connection lost"}`)
	if !handled || evType != "reconnecting" || !st.Reconnecting || st.ReconnectReason != "connection lost" || st.ConnectionMode != "connecting" {
		t.Fatalf("unexpected reconnecting event result: state=%+v", st)
	}
	if len(st.Logs) == 0 || !strings.Contains(st.Logs[len(st.Logs)-1], "reconnecting") {
		t.Fatalf("expected reconnecting log entry, got %v", st.Logs)
	}

	evType, _, handled = applyDPipeEvent(&st, `{"type":"status","mode":"relay","peers":1,"rtt_ms":null}`)
	if !handled || evType != "status" || st.Reconnecting || st.ReconnectReason != "" || st.ConnectionMode != "relay" || st.Peers != 1 || st.RttMs != nil {
		t.Fatalf("expected status to clear reconnecting and set relay/null rtt, got %+v", st)
	}

	evType, _, handled = applyDPipeEvent(&st, `{"type":"error","message":"endpoint closed"}`)
	if !handled || evType != "error" || st.LastError != "endpoint closed" {
		t.Fatalf("unexpected error event result: state=%+v", st)
	}
}

func TestExtractDumbpipeTicketFormats(t *testing.T) {
	sampleNode := "nodeaaabbbcccdddeeefffggghhhiii111222333444"
	sampleEndpoint := "endpointaaabbbcccdddeeefffggghhhiii111222333444"

	lines := []struct {
		line string
		want string
	}{
		{"Listening on 127.0.0.1:25565", ""},
		{"to connect, use: d-pipe connect-dual " + sampleNode, sampleNode},
		{"  " + sampleEndpoint + "  ", sampleEndpoint},
		{"ticket=\"" + sampleEndpoint + "\",", sampleEndpoint},
	}
	for _, tc := range lines {
		got := extractDumbpipeTicket(tc.line)
		if got != tc.want {
			t.Fatalf("extractDumbpipeTicket(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestIrohRoomCodeSignalingExchangeDualAndLegacy(t *testing.T) {
	bus := newInMemorySignalBus()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Cross-Play offer
	roomCross := GenerateRoomCode()
	tCross, kCross := deriveIrohSignaling(roomCross)
	go serveIrohSignalingLoop(ctx, bus, tCross, kCross, irohOfferInfo{
		Ticket:      "endpointcrossplay0123456789abcdefghijk",
		ServerName:  "CrossPlayRealm",
		WantJava:    true,
		WantBedrock: true,
		JavaPort:    25565,
		BedrockPort: 19132,
	})
	offer, err := exchangeIrohOfferViaBus(ctx, bus, strings.ToLower(roomCross))
	if err != nil {
		t.Fatalf("crossplay exchange failed: %v", err)
	}
	if !offer.WantJava || !offer.WantBedrock || offer.ServerName != "CrossPlayRealm" || offer.JavaPort != 25565 || offer.BedrockPort != 19132 {
		t.Fatalf("unexpected crossplay offer: %+v", offer)
	}

	// Bedrock-only offer
	roomBedrock := GenerateRoomCode()
	tBed, kBed := deriveIrohSignaling(roomBedrock)
	go serveIrohSignalingLoop(ctx, bus, tBed, kBed, irohOfferInfo{
		Ticket:      "endpointbedrockonly0123456789abcdefghi",
		ServerName:  "BedrockSMP",
		WantJava:    false,
		WantBedrock: true,
		BedrockPort: 19132,
	})
	offerBed, err := exchangeIrohOfferViaBus(ctx, bus, roomBedrock)
	if err != nil {
		t.Fatalf("bedrock exchange failed: %v", err)
	}
	if offerBed.WantJava || !offerBed.WantBedrock || offerBed.BedrockPort != 19132 {
		t.Fatalf("unexpected bedrock offer: %+v", offerBed)
	}

	// Legacy offer lacking WantJava / WantBedrock booleans
	legacy := decodeIrohOfferMsg(irohSignalMsg{
		Type:       "iroh_offer",
		Ticket:     "endpointlegacy0123456789abcdefghijklm",
		ServerName: "LegacyJava",
		JavaPort:   25565,
	})
	if !legacy.WantJava || legacy.WantBedrock || legacy.ServerName != "LegacyJava" {
		t.Fatalf("unexpected legacy offer decode: %+v", legacy)
	}
}

func TestBuildDPipeEnvAndSummarizeStderr(t *testing.T) {
	tmpRoot := t.TempDir()
	caFile := filepath.Join(tmpRoot, "cacerts.pem")
	if err := os.WriteFile(caFile, []byte("-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n"), 0o644); err != nil {
		t.Fatalf("write cacerts.pem: %v", err)
	}
	subTmp := filepath.Join(tmpRoot, "tmp")
	if err := os.MkdirAll(subTmp, 0o755); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}

	t.Setenv("RUST_BACKTRACE", "")
	t.Setenv("TMPDIR", subTmp)
	t.Setenv("SSL_CERT_FILE", "")
	if runtime.GOOS == "linux" {
		t.Setenv("SEKAILAB_PLATFORM", "android")
	}

	env := buildDPipeEnv()
	if got := getEnvFromSlice(env, "RUST_BACKTRACE"); got != "1" {
		t.Fatalf("expected RUST_BACKTRACE=1, got %q", got)
	}
	if got := getEnvFromSlice(env, "HOME"); got == "" {
		t.Fatalf("expected non-empty HOME")
	}
	if got := getEnvFromSlice(env, "TMPDIR"); got == "" {
		t.Fatalf("expected non-empty TMPDIR")
	}
	if runtime.GOOS == "linux" {
		if got := getEnvFromSlice(env, "SSL_CERT_FILE"); got != caFile {
			t.Fatalf("expected Android SSL_CERT_FILE=%q, got %q", caFile, got)
		}
	}

	summary := summarizeDPipeStderr([]string{
		"starting endpoint...",
		"thread 'main' panicked at src/main.rs:42:10:",
		"ndk_context not initialized",
		"note: run with RUST_BACKTRACE=1",
	}, nil)
	if !strings.Contains(summary, "panicked at") {
		t.Fatalf("expected panic line in summary, got %q", summary)
	}
}
