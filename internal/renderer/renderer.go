package renderer

import (
	"context"
	"log/slog"

	"castdeck/internal/state"
)

// Renderer defines the media player control contract (MPV, IINA, PotPlayer, etc.).
type Renderer interface {
	Name() string
	Start(ctx context.Context) error
	Stop() error
	SetMediaURL(url string, start string) error
	SetMediaTitle(title string) error
	Play() error
	Pause() error
	StopPlayback() error
	Seek(position string) error
	SetVolume(volume int) error
	SetMute(mute bool) error
	SetSpeed(speed float64) error
	SetAudioFile(url string) error
	SetSubtitleFile(path string, title string) error
	SetSubtitleVisible(visible bool) error
	ShowText(text string, durationMS int) error
}

// NoopRenderer is an in-memory renderer used during framework bring-up and tests.
type NoopRenderer struct {
	store  *state.Store
	logger *slog.Logger
}

// NewNoopRenderer creates a NoopRenderer backed by the shared state store.
func NewNoopRenderer(store *state.Store, logger *slog.Logger) *NoopRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &NoopRenderer{store: store, logger: logger}
}

func (r *NoopRenderer) Name() string                         { return "Noop" }
func (r *NoopRenderer) Start(context.Context) error          { return nil }
func (r *NoopRenderer) Stop() error                          { return nil }
func (r *NoopRenderer) SetSpeed(float64) error               { return nil }
func (r *NoopRenderer) SetAudioFile(string) error            { return nil }
func (r *NoopRenderer) SetSubtitleFile(string, string) error { return nil }
func (r *NoopRenderer) ShowText(string, int) error           { return nil }

func (r *NoopRenderer) SetMediaURL(url string, _ string) error {
	r.logger.Info("noop renderer load", "url", url)
	r.store.Update(func(s *state.Snapshot) {
		s.URL = url
		s.Position = "00:00:00"
		s.TransportState = state.StatePlaying
	})
	return nil
}

func (r *NoopRenderer) SetMediaTitle(title string) error {
	r.store.Update(func(s *state.Snapshot) { s.Title = title })
	return nil
}

func (r *NoopRenderer) Play() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StatePlaying })
	return nil
}

func (r *NoopRenderer) Pause() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StatePausedPlayback })
	return nil
}

func (r *NoopRenderer) StopPlayback() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	return nil
}

func (r *NoopRenderer) Seek(position string) error {
	r.store.Update(func(s *state.Snapshot) { s.Position = position })
	return nil
}

func (r *NoopRenderer) SetVolume(volume int) error {
	if volume < 0 {
		volume = 0
	} else if volume > 100 {
		volume = 100
	}
	r.store.Update(func(s *state.Snapshot) { s.Volume = volume })
	return nil
}

func (r *NoopRenderer) SetMute(mute bool) error {
	r.store.Update(func(s *state.Snapshot) { s.Mute = mute })
	return nil
}

func (r *NoopRenderer) SetSubtitleVisible(visible bool) error {
	r.store.Update(func(s *state.Snapshot) { s.DisplaySubtitle = visible })
	return nil
}
