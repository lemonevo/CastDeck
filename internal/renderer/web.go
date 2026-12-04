package renderer

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"castdeck/internal/config"
	"castdeck/internal/state"
)

// WebRenderer opens cast media URLs in the host's default web browser.
type WebRenderer struct {
	cfgStore *config.Store
	store    *state.Store
	logger   *slog.Logger

	mu sync.Mutex
}

// NewWebRenderer creates a browser-backed Renderer.
func NewWebRenderer(cfgStore *config.Store, store *state.Store, logger *slog.Logger) *WebRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &WebRenderer{cfgStore: cfgStore, store: store, logger: logger}
}

func (r *WebRenderer) Name() string                { return "Web" }
func (r *WebRenderer) Start(context.Context) error { return nil }
func (r *WebRenderer) Stop() error                 { return r.StopPlayback() }

func (r *WebRenderer) SetMediaURL(mediaURL string, _ string) error {
	trimmed := strings.TrimSpace(mediaURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("WebRenderer only supports http/https URLs")
	}
	if r.autoCopyEnabled() {
		copyToClipboard(trimmed)
	}
	if err := openURLInBrowser(trimmed); err != nil {
		return err
	}
	r.store.Update(func(s *state.Snapshot) {
		s.URL = trimmed
		s.TransportState = state.StatePlaying
	})
	return nil
}

func (r *WebRenderer) autoCopyEnabled() bool {
	if r.cfgStore == nil {
		return true
	}
	cfg := r.cfgStore.Get()
	if cfg.Extra == nil {
		return true
	}
	v, ok := cfg.Extra["Web_AutoCopy"]
	if !ok {
		return true
	}
	switch x := v.(type) {
	case float64:
		return x != 0
	case int:
		return x != 0
	case bool:
		return x
	default:
		return true
	}
}

func (r *WebRenderer) SetMediaTitle(title string) error {
	r.store.Update(func(s *state.Snapshot) { s.Title = title })
	return nil
}

func (r *WebRenderer) Play() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StatePlaying })
	return nil
}

func (r *WebRenderer) Pause() error { return nil }

func (r *WebRenderer) StopPlayback() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	return nil
}

func (r *WebRenderer) Seek(string) error                    { return nil }
func (r *WebRenderer) SetVolume(int) error                  { return nil }
func (r *WebRenderer) SetMute(bool) error                   { return nil }
func (r *WebRenderer) SetSpeed(float64) error               { return nil }
func (r *WebRenderer) SetAudioFile(string) error            { return nil }
func (r *WebRenderer) SetSubtitleFile(string, string) error { return nil }
func (r *WebRenderer) SetSubtitleVisible(bool) error        { return nil }
func (r *WebRenderer) ShowText(string, int) error           { return nil }

func openURLInBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}

func copyToClipboard(text string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("clip")
	default:
		return
	}
	cmd.Stdin = strings.NewReader(text)
	_ = cmd.Run()
}
