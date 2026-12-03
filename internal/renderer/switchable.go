package renderer

import (
	"context"
	"sync"
)

// SwitchableRenderer delegates all Renderer operations to the active backend
// so protocols and the HTTP server can hot-swap renderers without restarting.
type SwitchableRenderer struct {
	mu     sync.RWMutex
	active Renderer
}

// NewSwitchableRenderer wraps an initial Renderer.
func NewSwitchableRenderer(initial Renderer) *SwitchableRenderer {
	return &SwitchableRenderer{active: initial}
}

func (s *SwitchableRenderer) current() Renderer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.active
}

// Swap stops the previous renderer and starts next as the active backend.
func (s *SwitchableRenderer) Swap(ctx context.Context, next Renderer) error {
	s.mu.Lock()
	prev := s.active
	s.active = next
	s.mu.Unlock()
	if prev != nil && prev != next {
		_ = prev.Stop()
	}
	return next.Start(ctx)
}

func (s *SwitchableRenderer) Name() string                       { return s.current().Name() }
func (s *SwitchableRenderer) Start(ctx context.Context) error    { return s.current().Start(ctx) }
func (s *SwitchableRenderer) Stop() error                        { return s.current().Stop() }
func (s *SwitchableRenderer) SetMediaURL(u, st string) error     { return s.current().SetMediaURL(u, st) }
func (s *SwitchableRenderer) SetMediaTitle(t string) error       { return s.current().SetMediaTitle(t) }
func (s *SwitchableRenderer) Play() error                        { return s.current().Play() }
func (s *SwitchableRenderer) Pause() error                       { return s.current().Pause() }
func (s *SwitchableRenderer) StopPlayback() error                { return s.current().StopPlayback() }
func (s *SwitchableRenderer) Seek(pos string) error              { return s.current().Seek(pos) }
func (s *SwitchableRenderer) SetVolume(v int) error              { return s.current().SetVolume(v) }
func (s *SwitchableRenderer) SetMute(m bool) error               { return s.current().SetMute(m) }
func (s *SwitchableRenderer) SetSpeed(spd float64) error         { return s.current().SetSpeed(spd) }
func (s *SwitchableRenderer) SetAudioFile(u string) error        { return s.current().SetAudioFile(u) }
func (s *SwitchableRenderer) SetSubtitleFile(p, t string) error  { return s.current().SetSubtitleFile(p, t) }
func (s *SwitchableRenderer) SetSubtitleVisible(v bool) error    { return s.current().SetSubtitleVisible(v) }
func (s *SwitchableRenderer) ShowText(txt string, ms int) error  { return s.current().ShowText(txt, ms) }

// ApplyLiveSettings forwards live setting updates to the current backend if supported.
func (s *SwitchableRenderer) ApplyLiveSettings() {
	if live, ok := s.current().(interface{ ApplyLiveSettings() }); ok {
		live.ApplyLiveSettings()
	}
}
