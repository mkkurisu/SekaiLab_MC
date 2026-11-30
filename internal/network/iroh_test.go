package network

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMatchDumbpipeArchivePlatforms(t *testing.T) {
	tests := []struct {
		ver     string
		goos    string
		goarch  string
		wantArc string
		wantBin string
		wantZip bool
		wantErr bool
	}{
		{"v0.40.2", "windows", "amd64", "dumbpipe-v0.40.2-windows-x86_64.zip", "dumbpipe.exe", true, false},
		{"0.40.2", "linux", "amd64", "dumbpipe-v0.40.2-linux-x86_64.tar.gz", "dumbpipe", false, false},
		{"v0.40.2", "android", "arm64", "dumbpipe-v0.40.2-linux-aarch64.tar.gz", "dumbpipe", false, false},
		{"v0.40.2", "windows", "arm64", "", "", false, true},
	}

	for _, tc := range tests {
		arc, bin, isZip, err := matchDumbpipeArchive(tc.ver, tc.goos, tc.goarch)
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

func TestExtractDumbpipeTicketFormats(t *testing.T) {
	sampleNode := "nodeaaabbbcccdddeeefffggghhhiii111222333444"
	sampleEndpoint := "endpointaaabbbcccdddeeefffggghhhiii111222333444"

	lines := []struct {
		line string
		want string
	}{
		{"Listening on 127.0.0.1:25565", ""},
		{"to connect, use: dumbpipe connect-tcp " + sampleNode, sampleNode},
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

func TestIrohRoomCodeSignalingExchange(t *testing.T) {
	bus := newInMemorySignalBus()
	roomCode := GenerateRoomCode()
	expectedTicket := "endpointtestticket0123456789abcdefghijk"
	expectedServer := "ModdedSurvival"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	topicHash, aesKey := deriveIrohSignaling(roomCode)
	go serveIrohSignalingLoop(ctx, bus, topicHash, aesKey, expectedTicket, expectedServer, 25565)

	gotTicket, gotName, err := exchangeIrohTicketViaBus(ctx, bus, strings.ToLower(roomCode))
	if err != nil {
		t.Fatalf("exchangeIrohTicketViaBus failed: %v", err)
	}
	if gotTicket != expectedTicket || gotName != expectedServer {
		t.Fatalf("got (%q, %q), want (%q, %q)", gotTicket, gotName, expectedTicket, expectedServer)
	}
}
