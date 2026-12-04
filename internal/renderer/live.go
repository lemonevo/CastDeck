package renderer

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"castdeck/internal/config"
	"castdeck/internal/state"
)

// LiveEntry represents one channel parsed from macast_live.m3u8.
type LiveEntry struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// LiveRenderer extends MPVRenderer for IPTV/live-stream playback using macast_live.m3u8.
type LiveRenderer struct {
	*MPVRenderer
}

// NewLiveRenderer creates a LiveRenderer backed by MPVRenderer.
func NewLiveRenderer(cfgStore *config.Store, configDir, mpvPath string, store *state.Store, logger *slog.Logger) *LiveRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &LiveRenderer{
		MPVRenderer: NewMPVRenderer(cfgStore, configDir, mpvPath, store, logger),
	}
}

func (r *LiveRenderer) Name() string { return "Live" }

// LiveM3U8Path returns the expected macast_live.m3u8 path under configDir/renderer.
func LiveM3U8Path(configDir string) string {
	return filepath.Join(configDir, "renderer", "macast_live.m3u8")
}

// LoadLiveEntries reads channels from configDir/renderer/macast_live.m3u8 (or configDir/macast_live.m3u8).
func LoadLiveEntries(configDir string) []LiveEntry {
	for _, p := range []string{LiveM3U8Path(configDir), filepath.Join(configDir, "macast_live.m3u8")} {
		data, err := os.ReadFile(p)
		if err == nil {
			return ParseM3U8Entries(string(data))
		}
	}
	return nil
}

// ParseM3U8Entries extracts #EXTINF channel titles and stream URLs from an M3U/M3U8 playlist.
func ParseM3U8Entries(text string) []LiveEntry {
	var lines []string
	for _, raw := range strings.Split(text, "\n") {
		if line := strings.TrimSpace(raw); line != "" {
			lines = append(lines, line)
		}
	}
	var entries []LiveEntry
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "#EXTINF:") {
			title := "Channel"
			if _, after, ok := strings.Cut(line, ","); ok {
				if t := strings.TrimSpace(after); t != "" {
					title = t
				}
			}
			if i+1 < len(lines) && !strings.HasPrefix(lines[i+1], "#") {
				entries = append(entries, LiveEntry{
					Title: title,
					URL:   lines[i+1],
				})
				i++
			}
		}
	}
	return entries
}
