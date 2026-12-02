package airplay

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"castdeck/internal/config"
)

func TestDeriveLocalMACIsLocallyAdministeredAndStable(t *testing.T) {
	m1 := DeriveLocalMAC("CastDeck Living Room")
	m2 := DeriveLocalMAC("CastDeck Living Room")
	if m1 != m2 {
		t.Fatalf("expected deterministic MAC, got %s vs %s", m1, m2)
	}
	if !IsValidMAC(m1) {
		t.Fatalf("invalid MAC format: %s", m1)
	}
	firstOctet, err := strconv.ParseInt(strings.Split(m1, ":")[0], 16, 32)
	if err != nil || firstOctet&0x03 != 0x02 {
		t.Fatalf("expected locally-administered unicast MAC, got %s", m1)
	}
}

func TestBuildUxPlayArgsDarwinDefaultsAndOverrides(t *testing.T) {
	cfg := config.DefaultSettings()
	cfg.DLNAFriendlyName = "Macast\nAirPlay"
	args := BuildUxPlayArgs(cfg, true, true, 7200, "darwin")

	expectedMAC := DeriveLocalMAC("MacastAirPlay")
	want := []string{
		"-n", "MacastAirPlay",
		"-nh",
		"-m", expectedMAC,
		"-p", "7200",
		"-hls", "-nohold", "-nofreeze",
		"-fps", "60",
		"-vsync", "no",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("unexpected darwin args:\ngot:  %v\nwant: %v", args, want)
	}

	// AirPlay_Vsync="default" should omit -vsync flag
	cfg.Extra["AirPlay_Vsync"] = "default"
	cfg.Extra["AirPlay_VideoSink"] = "osxvideosink"
	args2 := BuildUxPlayArgs(cfg, true, true, 7200, "darwin")
	if slices.Contains(args2, "-vsync") {
		t.Fatalf("expected -vsync omitted when set to default, got %v", args2)
	}
	if !slices.Contains(args2, "osxvideosink") {
		t.Fatalf("expected osxvideosink in args: %v", args2)
	}
}

func TestParseEventAndErrorDetection(t *testing.T) {
	if ParseEvent("raop_rtp_mirror starting mirroring") != EventMirrorConnected {
		t.Fatal("expected EventMirrorConnected")
	}
	if ParseEvent("GStreamer error: Output window was closed") != EventWindowClosed {
		t.Fatal("expected EventWindowClosed")
	}
	if !OutputIndicatesUnsupportedOption([]string{"Unknown option: -nofreeze"}, "-nofreeze") {
		t.Fatal("expected unsupported option detection")
	}
	if !OutputIndicatesPortConflict([]string{"bind failed: Address already in use"}) {
		t.Fatal("expected port conflict detection")
	}
}
