package renderer

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"

	"castdeck/internal/config"
	"castdeck/internal/state"
)

const (
	potPlayerDefault64 = `C:\Program Files\DAUM\PotPlayer\PotPlayerMini64.exe`
	potPlayerDefault32 = `C:\Program Files (x86)\DAUM\PotPlayer\PotPlayerMini.exe`
)

// PotPlayerRenderer launches Windows PotPlayer for basic play/stop DLNA casting.
type PotPlayerRenderer struct {
	cfgStore *config.Store
	store    *state.Store
	logger   *slog.Logger

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	proc   *exec.Cmd
	sub    string
}

// NewPotPlayerRenderer creates a PotPlayer-backed Renderer.
func NewPotPlayerRenderer(cfgStore *config.Store, store *state.Store, logger *slog.Logger) *PotPlayerRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &PotPlayerRenderer{cfgStore: cfgStore, store: store, logger: logger}
}

func (r *PotPlayerRenderer) Name() string { return "PotPlayer" }

// FindPotPlayerBinary locates PotPlayer from config or standard Windows install directories.
func FindPotPlayerBinary(configured string) (string, error) {
	candidates := []string{
		strings.TrimSpace(configured),
		potPlayerDefault64,
		potPlayerDefault32,
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	if p, err := exec.LookPath("PotPlayerMini64.exe"); err == nil {
		return p, nil
	}
	return "", errors.New("PotPlayer not found; set Potplayer_Path in castdeck_setting.json")
}

func (r *PotPlayerRenderer) Start(ctx context.Context) error {
	r.mu.Lock()
	r.ctx, r.cancel = context.WithCancel(ctx)
	r.mu.Unlock()
	return nil
}

func (r *PotPlayerRenderer) Stop() error {
	_ = r.StopPlayback()
	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
	return nil
}

func (r *PotPlayerRenderer) SetMediaURL(mediaURL string, _ string) error {
	_ = r.StopPlayback()
	configured, _ := r.cfgStore.Get().Extra["Potplayer_Path"].(string)
	bin, err := FindPotPlayerBinary(configured)
	if err != nil {
		return err
	}
	r.mu.Lock()
	ctx := r.ctx
	sub := r.sub
	r.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	args := []string{mediaURL, "/autoplay"}
	if sub != "" {
		args = append(args, "/sub="+sub)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	r.mu.Lock()
	r.proc = cmd
	r.mu.Unlock()
	r.store.Update(func(s *state.Snapshot) {
		s.URL = mediaURL
		s.TransportState = state.StatePlaying
	})
	go func() {
		_ = cmd.Wait()
		r.mu.Lock()
		if r.proc == cmd {
			r.proc = nil
		}
		r.mu.Unlock()
		r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	}()
	return nil
}

func (r *PotPlayerRenderer) SetMediaTitle(title string) error {
	r.store.Update(func(s *state.Snapshot) { s.Title = title })
	return nil
}

func (r *PotPlayerRenderer) Play() error {
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StatePlaying })
	return nil
}

func (r *PotPlayerRenderer) Pause() error { return nil }

func (r *PotPlayerRenderer) StopPlayback() error {
	r.mu.Lock()
	proc := r.proc
	r.proc = nil
	r.mu.Unlock()
	if proc != nil && proc.Process != nil {
		_ = proc.Process.Kill()
	}
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	return nil
}

func (r *PotPlayerRenderer) Seek(string) error             { return nil }
func (r *PotPlayerRenderer) SetVolume(int) error           { return nil }
func (r *PotPlayerRenderer) SetMute(bool) error            { return nil }
func (r *PotPlayerRenderer) SetSpeed(float64) error        { return nil }
func (r *PotPlayerRenderer) SetAudioFile(string) error     { return nil }
func (r *PotPlayerRenderer) SetSubtitleVisible(bool) error { return nil }
func (r *PotPlayerRenderer) ShowText(string, int) error    { return nil }
func (r *PotPlayerRenderer) SetSubtitleFile(path, _ string) error {
	r.mu.Lock()
	r.sub = path
	r.mu.Unlock()
	return nil
}
