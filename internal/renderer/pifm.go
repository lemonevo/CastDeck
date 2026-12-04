package renderer

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"sync"

	"castdeck/internal/config"
	"castdeck/internal/state"
)

// PIFMRenderer streams MP3 audio via sox into Raspberry Pi pi_fm_rds FM transmitter.
type PIFMRenderer struct {
	cfgStore *config.Store
	store    *state.Store
	logger   *slog.Logger

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	sox    *exec.Cmd
	fm     *exec.Cmd
	fmIn   io.WriteCloser
}

// NewPIFMRenderer creates a PIFMRDS-backed Renderer for Raspberry Pi Linux.
func NewPIFMRenderer(cfgStore *config.Store, store *state.Store, logger *slog.Logger) *PIFMRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &PIFMRenderer{cfgStore: cfgStore, store: store, logger: logger}
}

func (r *PIFMRenderer) Name() string { return "PIFMRDS" }

func (r *PIFMRenderer) Start(ctx context.Context) error {
	r.mu.Lock()
	r.ctx, r.cancel = context.WithCancel(ctx)
	r.mu.Unlock()
	return nil
}

func (r *PIFMRenderer) Stop() error {
	_ = r.StopPlayback()
	r.mu.Lock()
	if r.fmIn != nil {
		_ = r.fmIn.Close()
		r.fmIn = nil
	}
	if r.fm != nil && r.fm.Process != nil {
		_ = r.fm.Process.Kill()
		r.fm = nil
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
	return nil
}

func (r *PIFMRenderer) ensureFM() (io.WriteCloser, error) {
	if r.fm != nil && r.fm.ProcessState == nil && r.fmIn != nil {
		return r.fmIn, nil
	}
	freq := "108"
	if r.cfgStore != nil {
		if extra := r.cfgStore.Get().Extra; extra != nil {
			if f, ok := extra["PIFM_Freq"]; ok && strings.TrimSpace(fmt.Sprint(f)) != "" {
				freq = strings.TrimSpace(fmt.Sprint(f))
			}
		}
	}
	ctx := r.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	fm := exec.CommandContext(ctx, "sudo", "pi_fm_rds", "-freq", freq, "-audio", "-")
	stdin, err := fm.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := fm.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	r.fm = fm
	r.fmIn = stdin
	go func() {
		_ = fm.Wait()
		r.mu.Lock()
		if r.fm == fm {
			r.fm = nil
			r.fmIn = nil
		}
		r.mu.Unlock()
	}()
	return stdin, nil
}

func (r *PIFMRenderer) SetMediaURL(mediaURL string, _ string) error {
	_ = r.StopPlayback()
	r.mu.Lock()
	stdin, err := r.ensureFM()
	ctx := r.ctx
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sox := exec.CommandContext(ctx, "sox", "-t", "mp3", mediaURL, "-t", "wav", "-")
	sox.Stdout = stdin
	if err := sox.Start(); err != nil {
		return err
	}
	r.mu.Lock()
	r.sox = sox
	r.mu.Unlock()
	r.store.Update(func(s *state.Snapshot) {
		s.URL = mediaURL
		s.TransportState = state.StatePlaying
	})
	go func() {
		_ = sox.Wait()
		r.mu.Lock()
		if r.sox == sox {
			r.sox = nil
		}
		r.mu.Unlock()
		r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	}()
	return nil
}

func (r *PIFMRenderer) SetMediaTitle(title string) error {
	r.store.Update(func(s *state.Snapshot) { s.Title = title })
	return nil
}

func (r *PIFMRenderer) Play() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StatePlaying })
	return nil
}

func (r *PIFMRenderer) Pause() error { return nil }

func (r *PIFMRenderer) StopPlayback() error {
	r.mu.Lock()
	sox := r.sox
	r.sox = nil
	r.mu.Unlock()
	if sox != nil && sox.Process != nil {
		_ = sox.Process.Kill()
	}
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	return nil
}

func (r *PIFMRenderer) Seek(string) error                    { return nil }
func (r *PIFMRenderer) SetVolume(int) error                  { return nil }
func (r *PIFMRenderer) SetMute(bool) error                   { return nil }
func (r *PIFMRenderer) SetSpeed(float64) error               { return nil }
func (r *PIFMRenderer) SetAudioFile(string) error            { return nil }
func (r *PIFMRenderer) SetSubtitleFile(string, string) error { return nil }
func (r *PIFMRenderer) SetSubtitleVisible(bool) error        { return nil }
func (r *PIFMRenderer) ShowText(string, int) error           { return nil }
