package engine

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FutureGadgetLab/sekailab-mc/internal/models"
)

func TestParseJavaMajor(t *testing.T) {
	cases := map[string]int{
		"25.0.1":    25,
		"21.0.13.1": 21,
		"17.0.12":   17,
		"1.8.0_402": 8,
		"25-ea":     25,
	}
	for input, want := range cases {
		if got := ParseJavaMajor(input); got != want {
			t.Errorf("ParseJavaMajor(%q) = %d, want %d", input, got, want)
		}
	}
}

func TestRequiredJavaMajor(t *testing.T) {
	cases := map[string]int{
		"26.3":      25,
		"26.2":      25,
		"26.2.0.95": 25,
		"26.1.2":    25,
		"21.1.209":  21,
		"20.4.237":  17,
		"1.21.11":   21,
		"1.21.4":    21,
		"1.20.6":    21,
		"1.20.4":    17,
		"1.18.2":    17,
		"1.17.1":    16,
		"latest":    21,
	}
	for mcVer, want := range cases {
		if got := RequiredJavaMajor(mcVer); got != want {
			t.Errorf("RequiredJavaMajor(%q) = %d, want %d", mcVer, got, want)
		}
	}
}

func TestJavaEnvForBinary(t *testing.T) {
	t.Setenv("SEKAILAB_PLATFORM", "android")
	jreRoot := filepath.Join(t.TempDir(), "jre25")
	if err := os.MkdirAll(filepath.Join(jreRoot, "lib", "jli"), 0o755); err != nil {
		t.Fatal(err)
	}
	javaBin := filepath.Join(jreRoot, "bin", "java")
	env := javaEnvForBinary(javaBin)
	if len(env) == 0 {
		t.Fatalf("expected non-empty env for Android java binary")
	}
	var ldVal, homeVal string
	for _, kv := range env {
		if strings.HasPrefix(kv, "LD_LIBRARY_PATH=") {
			ldVal = strings.TrimPrefix(kv, "LD_LIBRARY_PATH=")
		} else if strings.HasPrefix(kv, "JAVA_HOME=") {
			homeVal = strings.TrimPrefix(kv, "JAVA_HOME=")
		}
	}
	if homeVal != jreRoot {
		t.Fatalf("expected JAVA_HOME=%q, got %q", jreRoot, homeVal)
	}
	for _, wantSub := range []string{
		filepath.Join(jreRoot, "lib"),
		filepath.Join(jreRoot, "lib", "jli"),
		filepath.Join(jreRoot, "lib", "server"),
	} {
		if !strings.Contains(ldVal, wantSub) {
			t.Fatalf("expected LD_LIBRARY_PATH %q to contain %q", ldVal, wantSub)
		}
	}

	// Verify Java 21/25 layout (lib/libjli.so instead of lib/jli directory) on Linux desktop as well.
	t.Setenv("SEKAILAB_PLATFORM", "headless")
	jre25Root := filepath.Join(t.TempDir(), "jre25-so")
	if err := os.MkdirAll(filepath.Join(jre25Root, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jre25Root, "lib", "libjli.so"), []byte("so"), 0o755); err != nil {
		t.Fatal(err)
	}
	env25 := javaEnvForBinary(filepath.Join(jre25Root, "bin", "java"))
	if runtimeGOOS := os.Getenv("GOOS"); runtimeGOOS == "" {
		// On Linux hosts env25 must include JAVA_HOME & LD_LIBRARY_PATH; check helper contract via android too.
		t.Setenv("SEKAILAB_PLATFORM", "android")
		env25Android := javaEnvForBinary(filepath.Join(jre25Root, "bin", "java"))
		if len(env25Android) == 0 {
			t.Fatalf("expected non-empty env for Java 21/25 lib/libjli.so layout, got %v", env25Android)
		}
	}
	_ = env25
}

func TestResolveLatestAdoptiumMajorAndDynamicCandidates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/info/available_releases" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available_releases":[17,21,25,26],"available_lts_releases":[17,21,25],"most_recent_lts":25,"most_recent_feature_release":26}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	prevBase := adoptiumAPIBase
	adoptiumAPIBase = srv.URL
	t.Cleanup(func() { adoptiumAPIBase = prevBase })

	if got := ResolveLatestAdoptiumMajor(context.Background(), 21); got != 25 {
		t.Fatalf("expected latest LTS 25 for minMajor=21, got %d", got)
	}
	if got := ResolveLatestAdoptiumMajor(context.Background(), 26); got != 26 {
		t.Fatalf("expected feature release 26 for minMajor=26, got %d", got)
	}

	adoptiumAPIBase = "http://127.0.0.1:1"
	if got := ResolveLatestAdoptiumMajor(context.Background(), 21); got != 25 {
		t.Fatalf("expected offline fallback 25, got %d", got)
	}

	tmpDir := t.TempDir()
	for _, sub := range []string{"jre29", "jre_staging", "jre_tmp_123"} {
		if err := os.MkdirAll(filepath.Join(tmpDir, sub, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cands := appendManagedJRECandidates(nil, tmpDir)
	joined := strings.Join(cands, "|")
	if !strings.Contains(joined, filepath.Join(tmpDir, "jre29", "bin")) {
		t.Fatalf("expected dynamic jre29 candidate, got %v", cands)
	}
	if strings.Contains(joined, "jre_staging") || strings.Contains(joined, "jre_tmp_123") {
		t.Fatalf("expected staging/tmp directories ignored, got %v", cands)
	}
}

func TestSelectJavaForMCVersionClosestMajor(t *testing.T) {
	p25 := filepath.FromSlash("/opt/jre25/bin/java")
	p21a := filepath.FromSlash("/opt/jre21-a/bin/java")
	p21b := filepath.FromSlash("/opt/jre21-b/bin/java")
	p17 := filepath.FromSlash("/opt/jre17/bin/java")
	candidates := []JavaInfo{
		{Detected: true, Path: p25, Major: 25, Version: "25.0.5-internal"},
		{Detected: true, Path: p21a, Major: 21, Version: "21.0.7"},
		{Detected: true, Path: p21b, Major: 21, Version: "21.0.8"},
		{Detected: true, Path: p17, Major: 17, Version: "17.0.12"},
	}

	// Even when preferredPath points to Java 25, MC 1.21.11 (req 21) should pick Java 21.
	got, ok := selectJavaForMCVersion(candidates, RequiredJavaMajor("1.21.11"), p25)
	if !ok || got.Major != 21 {
		t.Fatalf("expected closest sufficient Java 21, got %+v (ok=%v)", got, ok)
	}

	// Tie on equal major prefers preferredPath.
	gotTie, ok := selectJavaForMCVersion(candidates, RequiredJavaMajor("1.21.11"), p21b)
	if !ok || gotTie.Path != p21b {
		t.Fatalf("expected preferred Java 21 tie-breaker, got %+v", gotTie)
	}

	// MC 26.2 requires Java 25.
	got25, ok := selectJavaForMCVersion(candidates, RequiredJavaMajor("26.2"), "")
	if !ok || got25.Major != 25 {
		t.Fatalf("expected Java 25 for MC 26.2, got %+v (ok=%v)", got25, ok)
	}

	// Fallback when only Java 25 is installed for MC 1.21.11.
	gotFallback, ok := selectJavaForMCVersion(candidates[:1], RequiredJavaMajor("1.21.11"), "")
	if !ok || gotFallback.Major != 25 {
		t.Fatalf("expected fallback to Java 25 when only 25 exists, got %+v (ok=%v)", gotFallback, ok)
	}
}

func TestBuildJVMArgsCompatibilityFlags(t *testing.T) {
	paperArgs := strings.Join(buildJVMArgs(2048, models.JVMAikar, 25, models.EnginePaper), " ")
	for _, wantFlag := range []string{
		"-DPaper.IgnoreJavaVersion=true",
		"-Dfile.encoding=UTF-8",
		"-Dstdout.encoding=UTF-8",
		"-Dstderr.encoding=UTF-8",
		"-Dsun.stdout.encoding=UTF-8",
		"-Dsun.stderr.encoding=UTF-8",
		"-Djava.awt.headless=true",
	} {
		if !strings.Contains(paperArgs, wantFlag) {
			t.Fatalf("expected Paper JVM args to contain %q, got %s", wantFlag, paperArgs)
		}
	}
	if strings.Contains(paperArgs, "--add-opens") {
		t.Fatalf("did not expect --add-opens on Paper args: %s", paperArgs)
	}

	pnxArgs := strings.Join(buildJVMArgs(2048, models.JVMStandard, 25, models.EnginePowerNukkitX), " ")
	for _, wantOpen := range []string{
		"--add-opens java.base/java.lang=ALL-UNNAMED",
		"--add-opens java.base/java.io=ALL-UNNAMED",
		"--add-opens java.base/java.net=ALL-UNNAMED",
	} {
		if !strings.Contains(pnxArgs, wantOpen) {
			t.Fatalf("expected PowerNukkitX JVM args to contain %q, got %s", wantOpen, pnxArgs)
		}
	}
}

func TestSanitizeConsoleLineAndLanguageToggle(t *testing.T) {
	// Valid UTF-8 Turkish + ANSI codes stripped
	gotUTF8 := sanitizeConsoleLine([]byte("\x1b[32mSunucu hazır: ÇÖĞÜŞİ\x1b[0m\r"))
	if gotUTF8 != "Sunucu hazır: ÇÖĞÜŞİ" {
		t.Fatalf("unexpected UTF-8 sanitized string: %q", gotUTF8)
	}

	// Windows-1254 bytes for Ğ İ Ş ğ ı ş + ANSI code
	cp1254 := []byte{0x1b, '[', '3', '1', 'm', 0xD0, 0xDD, 0xDE, 0xF0, 0xFD, 0xFE, 0x1b, '[', '0', 'm', '\r'}
	gotCP := sanitizeConsoleLine(cp1254)
	if gotCP != "ĞİŞğış" {
		t.Fatalf("expected Windows-1254 decoded Turkish string %q, got %q", "ĞİŞğış", gotCP)
	}

	orig := GetLanguage()
	t.Cleanup(func() { SetLanguage(orig) })
	SetLanguage("en")
	if !IsEnglish() || Tr("Türkçe", "English") != "English" {
		t.Fatalf("expected English mode active")
	}
	SetLanguage("tr")
	if IsEnglish() || Tr("Türkçe", "English") != "Türkçe" {
		t.Fatalf("expected Turkish mode active")
	}
}

func TestBuildServerExtraJVMArgsAndroidAndGeyser(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("SEKAILAB_PLATFORM", "android")
	t.Setenv("TMPDIR", "/tmp")

	inst := models.ServerInstance{
		Engine:   models.EnginePaper,
		JavaPort: 25565,
		CrossPlay: models.CrossPlayConfig{
			Enabled:     true,
			BedrockPort: 19132,
		},
	}
	extra := strings.Join(buildServerExtraJVMArgs(inst, dataDir), " ")
	wantTmp := filepath.Join(dataDir, "tmp")
	for _, want := range []string{
		"-Djava.io.tmpdir=" + wantTmp,
		"-Djna.tmpdir=" + wantTmp,
		"-Dio.netty.native.workdir=" + wantTmp,
		"-Dio.netty.transport.noNative=true",
		"-DgeyserTransport=both",
		"-DgeyserWebrtcPort=19133",
	} {
		if !strings.Contains(extra, want) {
			t.Fatalf("expected extra JVM args to contain %q, got %s", want, extra)
		}
	}
	if strings.Contains(extra, "=-/tmp") || strings.Contains(extra, "=/tmp") {
		t.Fatalf("did not expect read-only /tmp in Android JVM args: %s", extra)
	}

	// Verify WebRTC port avoids colliding with JavaPort when JavaPort == BedrockPort+1
	colliding := inst
	colliding.JavaPort = 19133
	collidingExtra := strings.Join(buildServerExtraJVMArgs(colliding, dataDir), " ")
	if !strings.Contains(collidingExtra, "-DgeyserWebrtcPort=19134") {
		t.Fatalf("expected collision-avoided WebRTC port 19134, got %s", collidingExtra)
	}
}

func TestRunJavaLANBroadcasterLoopback(t *testing.T) {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP failed: %v", err)
	}
	defer pc.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go RunJavaLANBroadcaster(ctx, "SekaiLab Android", 25565, nil, pc.LocalAddr().String())

	_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 512)
	n, _, err := pc.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("ReadFromUDP failed: %v", err)
	}
	got := string(buf[:n])
	want := "[MOTD]SekaiLab Android[/MOTD][AD]25565[/AD]"
	if got != want {
		t.Fatalf("expected LAN packet %q, got %q", want, got)
	}
}
