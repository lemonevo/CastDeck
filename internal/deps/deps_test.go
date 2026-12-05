package deps

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"castdeck/internal/config"
)

func TestCheckAirPlayPlatformClassification(t *testing.T) {
	cfg := config.DefaultSettings()

	// macOS: mDNSResponder is built-in, never flagged as missing.
	mac := CheckAirPlay(cfg, "", "darwin")
	if !mac.MDNS.Installed || mac.MDNS.Name != "mDNSResponder" {
		t.Fatalf("expected macOS mDNSResponder to be built-in/installed, got %+v", mac.MDNS)
	}

	// Windows: requires Apple Bonjour (mDNS) and uxplay.exe.
	win := CheckAirPlay(cfg, "", "windows")
	if win.MDNS.Name != "Apple Bonjour" || win.MDNS.DownloadURL == "" {
		t.Fatalf("expected Windows Bonjour metadata, got %+v", win.MDNS)
	}
	if win.UxPlay.DownloadURL == "" || !strings.Contains(win.UxPlay.HintZH, "uxplay.exe") {
		t.Fatalf("expected Windows UxPlay metadata, got %+v", win.UxPlay)
	}

	// Linux: requires avahi-daemon and uxplay.
	lin := CheckAirPlay(cfg, "", "linux")
	if lin.MDNS.Name != "Avahi (avahi-daemon)" || !strings.Contains(lin.MDNS.InstallCmd, "avahi") {
		t.Fatalf("expected Linux Avahi metadata, got %+v", lin.MDNS)
	}
	if !strings.Contains(lin.UxPlay.InstallCmd, "uxplay") {
		t.Fatalf("expected Linux uxplay install command, got %+v", lin.UxPlay)
	}
}

func TestCheckMPVMetadataAcrossPlatforms(t *testing.T) {
	win := CheckMPV("", "windows")
	if win.DownloadURL == "" || !strings.Contains(win.InstallCmd, "winget") {
		t.Fatalf("expected Windows MPV winget/download guidance, got %+v", win)
	}
	mac := CheckMPV("", "darwin")
	if !mac.Installed && (mac.DownloadURL == "" || !strings.Contains(mac.InstallCmd, "brew")) {
		t.Fatalf("expected macOS MPV brew/download guidance, got %+v", mac)
	}
	lin := CheckMPV("", "linux")
	if !lin.Installed && !strings.Contains(lin.InstallCmd, "mpv") {
		t.Fatalf("expected Linux MPV install guidance, got %+v", lin)
	}
}

func TestCheckAirPlayFindsPluginDirUxPlay(t *testing.T) {
	tmp := t.TempDir()
	apDir := filepath.Join(tmp, "airplay")
	if err := os.MkdirAll(apDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binName := "uxplay"
	if runtime.GOOS == "windows" {
		binName = "uxplay.exe"
	}
	fakeBin := filepath.Join(apDir, binName)
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ap := CheckAirPlay(config.DefaultSettings(), tmp, runtime.GOOS)
	if !ap.UxPlay.Installed || ap.UxPlay.Path != fakeBin {
		t.Fatalf("expected CheckAirPlay to find plugin-dir uxplay at %s, got %+v", fakeBin, ap.UxPlay)
	}
}
