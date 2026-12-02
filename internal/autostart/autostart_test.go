package autostart

import (
	"strings"
	"testing"
)

func TestBuildLaunchAgentPlistAndDesktopEntry(t *testing.T) {
	plist := string(BuildLaunchAgentPlist("/Applications/CastDeck.app/Contents/MacOS/CastDeck"))
	if !strings.Contains(plist, AppLabel) || !strings.Contains(plist, "<key>RunAtLoad</key>") {
		t.Fatalf("unexpected LaunchAgent plist:\n%s", plist)
	}

	desktop := string(BuildDesktopEntry("/usr/local/bin/macast-go"))
	if !strings.Contains(desktop, "[Desktop Entry]") || !strings.Contains(desktop, "X-GNOME-Autostart-enabled=true") {
		t.Fatalf("unexpected .desktop entry:\n%s", desktop)
	}
}
