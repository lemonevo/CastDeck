package autostart

import (
	"fmt"
	"html"
	"os"
)

const (
	AppLabel    = "com.lemonevo.castdeck"
	WindowsName = "CastDeck"
)

// Sync enables or disables OS login autostart for the current executable.
func Sync(enabled bool) error {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return fmt.Errorf("resolve executable: %w", err)
	}
	return syncForOS(enabled, exe)
}

// BuildLaunchAgentPlist renders a macOS LaunchAgent plist for execPath.
func BuildLaunchAgentPlist(execPath string) []byte {
	escaped := html.EscapeString(execPath)
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <false/>
</dict>
</plist>
`, AppLabel, escaped))
}

// BuildDesktopEntry renders an XDG autostart .desktop entry for Linux.
func BuildDesktopEntry(execPath string) []byte {
	return []byte(fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=CastDeck
Exec=%q
Hidden=false
NoDisplay=false
X-GNOME-Autostart-enabled=true
`, execPath))
}
