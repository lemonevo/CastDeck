package renderer

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/procutil"
	"castdeck/internal/state"
)

const (
	obsVolume    = 1
	obsTimePos   = 2
	obsPause     = 3
	obsMute      = 4
	obsDuration  = 5
	obsTrackList = 6
	obsSpeed     = 7
	obsSub       = 8
)

// MPVRenderer controls a local mpv instance via JSON IPC.
type MPVRenderer struct {
	cfgStore      *config.Store
	configDir     string
	rtxScriptPath string
	mpvPath       string
	ipcPath       string
	store         *state.Store
	logger        *slog.Logger

	mu           sync.Mutex
	cmdMu        sync.Mutex
	conn         net.Conn
	proc         *exec.Cmd
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	playing      bool
	paused       bool
	fileLoaded   bool
	deferred     map[string]func()
	ipcConnected bool

	// onFileLoaded, when set, runs after each successful file load (used by the
	// IINA renderer to raise its window to the front once playback begins).
	onFileLoaded func()
}

// NewMPVRenderer creates an MPVRenderer using the configured mpv executable path.
func NewMPVRenderer(cfgStore *config.Store, configDir, mpvPath string, store *state.Store, logger *slog.Logger) *MPVRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &MPVRenderer{
		cfgStore:  cfgStore,
		configDir: configDir,
		mpvPath:   mpvPath,
		ipcPath:   defaultIPCPath(),
		store:     store,
		logger:    logger,
		deferred:  make(map[string]func()),
	}
}

// settings returns a consistent snapshot of the current settings.
func (r *MPVRenderer) settings() *config.Settings { return r.cfgStore.Get() }

func (r *MPVRenderer) Name() string { return "MPV" }

// FindMPVBinary locates the mpv executable across PATH and common OS install locations.
func FindMPVBinary(configured string) (string, error) {
	if strings.TrimSpace(configured) != "" {
		if path, err := exec.LookPath(strings.TrimSpace(configured)); err == nil {
			return preferWindowsExe(path), nil
		}
	}
	if runtime.GOOS == "windows" {
		if path, err := exec.LookPath("mpv.exe"); err == nil {
			return path, nil
		}
	}
	if path, err := exec.LookPath("mpv"); err == nil {
		return preferWindowsExe(path), nil
	}
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/opt/homebrew/bin/mpv",
			"/usr/local/bin/mpv",
			"/opt/local/bin/mpv",
			"/Applications/mpv.app/Contents/MacOS/mpv",
		}
	case "windows":
		candidates = []string{
			`C:\Program Files\MPV Player\mpv.exe`,
			`C:\Program Files\mpv\mpv.exe`,
		}
		if lad := os.Getenv("LOCALAPPDATA"); lad != "" {
			candidates = append(candidates,
				filepath.Join(lad, "Programs", "mpv", "mpv.exe"),
				filepath.Join(lad, "Microsoft", "WinGet", "Links", "mpv.exe"),
			)
		}
		if cfgDir, err := config.DefaultConfigDir(); err == nil {
			candidates = append(candidates, filepath.Join(cfgDir, "bin", "mpv", "mpv.exe"))
		}
	case "linux":
		candidates = []string{"/usr/bin/mpv", "/usr/local/bin/mpv", "/snap/bin/mpv"}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("mpv binary not found in PATH or standard locations")
}

// preferWindowsExe swaps mpv.com for sibling mpv.exe on Windows so killing the
// tracked process does not orphan a child mpv.exe or flash a console window.
func preferWindowsExe(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}
	if strings.EqualFold(filepath.Ext(path), ".com") {
		exe := path[:len(path)-4] + ".exe"
		if st, err := os.Stat(exe); err == nil && !st.IsDir() {
			return exe
		}
	}
	return path
}

// BuildMPVArgs constructs mpv CLI arguments matching CastDeck settings.
func BuildMPVArgs(cfg *config.Settings, ipcPath, configDir, rtxScriptPath, goos string, rtxCap RTXCapability) []string {
	args := []string{
		"--input-ipc-server=" + ipcPath,
		"--image-display-duration=inf",
		"--idle=yes",
		"--no-terminal",
		"--on-all-workspaces",
		"--save-position-on-quit=yes",
		"--script-opts=osc-timetotal=yes,osc-layout=bottombar,osc-title=${title},osc-showwindowed=yes,osc-seekbarstyle=bar,osc-visibility=auto",
	}

	if cfg.PlayerOntop == 1 {
		args = append(args, "--ontop")
	}

	posCoords := [][2]int{{2, 5}, {2, 98}, {98, 5}, {98, 98}, {50, 50}}
	pos := cfg.PlayerPosition
	if pos < 0 || pos >= len(posCoords) {
		if goos == "darwin" {
			pos = 4
		} else {
			pos = 2
		}
	}
	args = append(args, fmt.Sprintf("--geometry=%d%%:%d%%", posCoords[pos][0], posCoords[pos][1]))

	size := cfg.PlayerSize
	if size < 0 || size > 4 {
		size = 2
	}
	switch {
	case size <= 2:
		pct := int(15 - 2.5*float64(size) + 7.5*float64(size*size))
		args = append(args, fmt.Sprintf("--autofit=%d%%", pct))
	case size == 3:
		args = append(args, "--autofit-larger=90%")
	case size == 4:
		args = append(args, "--fullscreen")
	}

	if goos == "darwin" {
		// "regular" (not "accessory") lets the mpv window become a normal
		// foreground window; focus-on=open then brings it to the front when a cast
		// starts, so it is not left behind the browser. An accessory app can never
		// come to the foreground, which was why casts appeared hidden.
		args = append(args,
			"--ontop-level=system",
			"--macos-app-activation-policy=regular",
			"--focus-on=open",
		)
	}

	if configDir != "" {
		scriptsDir := filepath.Join(configDir, "scripts")
		if entries, err := os.ReadDir(scriptsDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".lua") {
					args = append(args, "--script="+filepath.Join(scriptsDir, e.Name()))
				}
			}
		}
	}

	rtxArgs := BuildRTXMPVArgs(cfg, rtxScriptPath, goos, rtxCap)
	switch {
	case cfg.PlayerHW == 0:
		args = append(args, "--hwdec=no")
	case len(rtxArgs) > 0:
		args = append(args, "--hwdec=d3d11va")
	case cfg.PlayerHW == 2:
		args = append(args, "--hwdec=auto-safe")
		if goos == "darwin" {
			args = append(args, "--macos-force-dedicated-gpu=yes")
		}
	default:
		args = append(args, "--hwdec=auto-safe")
	}
	args = append(args, rtxArgs...)
	return args
}

// Start launches the mpv subprocess and starts the JSON IPC reader loop.
func (r *MPVRenderer) Start(ctx context.Context) error {
	bin, err := FindMPVBinary(r.mpvPath)
	if err != nil {
		return err
	}
	r.mpvPath = bin

	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()

	r.wg.Add(2)
	go r.superviseMPV(runCtx)
	go r.runIPCLoop(runCtx)
	return nil
}

// Stop sends quit over IPC, stops the mpv process, and cleans up the IPC socket.
func (r *MPVRenderer) Stop() error {
	_ = r.sendCommand([]any{"quit"})
	r.mu.Lock()
	cancel := r.cancel
	proc := r.proc
	conn := r.conn
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	if proc != nil && proc.Process != nil {
		_ = proc.Process.Kill()
	}
	r.wg.Wait()
	cleanupMPVIPCPath(r.ipcPath)
	return nil
}

func (r *MPVRenderer) superviseMPV(ctx context.Context) {
	defer r.wg.Done()
	failures := 0
	for ctx.Err() == nil && failures < 3 {
		cleanupMPVIPCPath(r.ipcPath)
		args := BuildMPVArgs(r.settings(), r.ipcPath, r.configDir, r.rtxScriptPath, runtime.GOOS, DetectRTXCapability())
		cmd := exec.CommandContext(ctx, r.mpvPath, args...)
		procutil.NoConsoleWindow(cmd)
		r.logger.Info("starting mpv", "path", r.mpvPath, "ipc", r.ipcPath)

		if err := cmd.Start(); err != nil {
			r.logger.Error("failed to start mpv", "err", err)
			failures++
			select {
			case <-ctx.Done():
				return
			case <-time.After(1 * time.Second):
				continue
			}
		}

		r.mu.Lock()
		r.proc = cmd
		r.mu.Unlock()

		_ = cmd.Wait()
		r.logger.Info("mpv process exited")

		r.mu.Lock()
		connectedOnce := r.ipcConnected
		r.proc = nil
		r.mu.Unlock()

		if ctx.Err() != nil {
			return
		}
		if !connectedOnce {
			failures++
			select {
			case <-ctx.Done():
				return
			case <-time.After(1 * time.Second):
			}
		}
	}
}

func (r *MPVRenderer) runIPCLoop(ctx context.Context) {
	defer r.wg.Done()
	for ctx.Err() == nil {
		conn, err := dialMPVIPC(r.ipcPath)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(400 * time.Millisecond):
				continue
			}
		}
		r.attachIPCConn(ctx, conn)
	}
}

func (r *MPVRenderer) attachIPCConn(ctx context.Context, conn net.Conn) {
	r.mu.Lock()
	r.conn = conn
	r.ipcConnected = true
	r.mu.Unlock()

	defer func() {
		_ = conn.Close()
		r.mu.Lock()
		if r.conn == conn {
			r.conn = nil
		}
		r.mu.Unlock()
	}()

	r.registerObservers()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		r.HandleIPCMessage(scanner.Bytes())
	}
}

func (r *MPVRenderer) registerObservers() {
	props := []struct {
		id   int
		name string
	}{
		{obsVolume, "volume"},
		{obsTimePos, "time-pos"},
		{obsPause, "pause"},
		{obsMute, "mute"},
		{obsDuration, "duration"},
		{obsTrackList, "track-list"},
		{obsSpeed, "speed"},
		{obsSub, "sub-visibility"},
	}
	for _, p := range props {
		_ = r.sendCommand([]any{"observe_property", p.id, p.name})
	}
	_ = r.SetVolume(r.settings().PlayerDefaultVolume)
}

// HandleIPCMessage processes one JSON line emitted by mpv over IPC.
func (r *MPVRenderer) HandleIPCMessage(line []byte) {
	var msg map[string]any
	if err := json.Unmarshal(line, &msg); err != nil {
		return
	}

	if ev, ok := msg["event"].(string); ok {
		switch ev {
		case "file-loaded":
			r.mu.Lock()
			r.fileLoaded = true
			orderedKeys := []string{"audio", "subtitle", "subtitle_visible"}
			var actions []func()
			for _, k := range orderedKeys {
				if fn, ok := r.deferred[k]; ok {
					actions = append(actions, fn)
					delete(r.deferred, k)
				}
			}
			for k, fn := range r.deferred {
				actions = append(actions, fn)
				delete(r.deferred, k)
			}
			r.mu.Unlock()
			for _, fn := range actions {
				fn()
			}
			r.mu.Lock()
			cb := r.onFileLoaded
			r.mu.Unlock()
			if cb != nil {
				cb()
			}
			return
		case "start-file":
			r.mu.Lock()
			r.playing = true
			r.mu.Unlock()
			return
		case "playback-restart":
			r.mu.Lock()
			paused := r.paused
			r.mu.Unlock()
			r.store.Update(func(s *state.Snapshot) {
				if paused {
					s.TransportState = state.StatePausedPlayback
				} else {
					s.TransportState = state.StatePlaying
				}
			})
			return
		case "idle":
			r.mu.Lock()
			r.playing = false
			r.mu.Unlock()
			r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
			return
		case "end-file":
			r.mu.Lock()
			r.playing = false
			r.mu.Unlock()
			reason, _ := msg["reason"].(string)
			r.store.Update(func(s *state.Snapshot) {
				switch reason {
				case "error":
					s.TransportState = state.StateStopped
					s.TransportStatus = "ERROR_OCCURRED"
				case "eof":
					s.TransportState = state.StateNoMediaPresent
					s.TransportStatus = "OK"
				default:
					s.TransportState = state.StateStopped
					s.TransportStatus = "OK"
				}
			})
			return
		}
	}

	idFloat, hasID := msg["id"].(float64)
	if !hasID {
		return
	}
	switch int(idFloat) {
	case obsVolume:
		if v, ok := msg["data"].(float64); ok {
			r.store.Update(func(s *state.Snapshot) { s.Volume = int(v) })
		}
	case obsTimePos:
		pos := "00:00:00"
		if v, ok := msg["data"].(float64); ok && v >= 0 {
			pos = FormatSeconds(int(v))
		}
		r.store.Update(func(s *state.Snapshot) { s.Position = pos })
	case obsDuration:
		dur := "00:00:00"
		if v, ok := msg["data"].(float64); ok && v >= 0 {
			dur = FormatSeconds(int(v))
		}
		r.store.Update(func(s *state.Snapshot) { s.Duration = dur })
	case obsPause:
		if paused, ok := msg["data"].(bool); ok {
			r.mu.Lock()
			r.paused = paused
			playing := r.playing
			r.mu.Unlock()
			if playing {
				r.store.Update(func(s *state.Snapshot) {
					if paused {
						s.TransportState = state.StatePausedPlayback
					} else {
						s.TransportState = state.StatePlaying
					}
				})
			}
		}
	case obsMute:
		if muted, ok := msg["data"].(bool); ok {
			r.store.Update(func(s *state.Snapshot) { s.Mute = muted })
		}
	case obsSpeed:
		if spd, ok := msg["data"].(float64); ok {
			r.store.Update(func(s *state.Snapshot) { s.Speed = strconv.FormatFloat(spd, 'f', -1, 64) })
		}
	case obsSub:
		if vis, ok := msg["data"].(bool); ok {
			r.store.Update(func(s *state.Snapshot) { s.DisplaySubtitle = vis })
		}
	}
}

func (r *MPVRenderer) sendCommand(cmd []any) error {
	payload, err := json.Marshal(map[string]any{"command": cmd})
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	r.cmdMu.Lock()
	defer r.cmdMu.Unlock()

	r.mu.Lock()
	conn := r.conn
	r.mu.Unlock()
	if conn == nil {
		return errors.New("mpv ipc not connected")
	}
	_, err = conn.Write(payload)
	return err
}

func (r *MPVRenderer) deferOnFileLoaded(kind string, fn func()) {
	r.mu.Lock()
	loaded := r.fileLoaded
	if !loaded {
		r.deferred[kind] = fn
	}
	r.mu.Unlock()
	if loaded {
		fn()
	}
}

func (r *MPVRenderer) SetMediaURL(mediaURL string, start string) error {
	if strings.TrimSpace(start) == "" {
		start = "0"
	}
	opts := "start=" + start
	if r.settings().PlayerSize == 4 {
		opts += ",fullscreen=yes"
	}
	r.mu.Lock()
	r.fileLoaded = false
	r.mu.Unlock()
	return r.sendCommand([]any{"loadfile", mediaURL, "replace", "-1", opts})
}

func (r *MPVRenderer) SetMediaTitle(title string) error {
	return r.sendCommand([]any{"set_property", "title", title})
}

func (r *MPVRenderer) Play() error {
	if err := r.sendCommand([]any{"set_property", "pause", false}); err != nil {
		return err
	}
	_ = r.ShowText("Resume", 1000)
	return nil
}

func (r *MPVRenderer) Pause() error {
	if err := r.sendCommand([]any{"set_property", "pause", true}); err != nil {
		return err
	}
	_ = r.ShowText("Pause", 1000)
	return nil
}

func (r *MPVRenderer) StopPlayback() error {
	return r.sendCommand([]any{"stop"})
}

func (r *MPVRenderer) Seek(position string) error {
	return r.sendCommand([]any{"seek", position, "absolute"})
}

func (r *MPVRenderer) SetVolume(volume int) error {
	if volume < 0 {
		volume = 0
	} else if volume > 100 {
		volume = 100
	}
	if err := r.sendCommand([]any{"set_property", "volume", volume}); err != nil {
		return err
	}
	_ = r.ShowText(fmt.Sprintf("Volume: %d", volume), 1000)
	return nil
}

func (r *MPVRenderer) SetMute(mute bool) error {
	return r.sendCommand([]any{"set_property", "mute", boolYesNo(mute)})
}

func (r *MPVRenderer) SetSpeed(speed float64) error {
	return r.sendCommand([]any{"set_property", "speed", speed})
}

func (r *MPVRenderer) SetAudioFile(audioURL string) error {
	if strings.TrimSpace(audioURL) == "" {
		return nil
	}
	r.deferOnFileLoaded("audio", func() {
		_ = r.sendCommand([]any{"audio-add", audioURL, "select"})
	})
	return nil
}

func (r *MPVRenderer) SetSubtitleFile(path string, title string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	r.deferOnFileLoaded("subtitle", func() {
		_ = r.sendCommand([]any{"sub-add", path, "select", title})
	})
	return nil
}

func (r *MPVRenderer) SetSubtitleVisible(visible bool) error {
	r.deferOnFileLoaded("subtitle_visible", func() {
		_ = r.sendCommand([]any{"set_property", "sub-visibility", boolYesNo(visible)})
	})
	return nil
}

func (r *MPVRenderer) ShowText(text string, durationMS int) error {
	return r.sendCommand([]any{"show-text", text, durationMS})
}

// ApplyLiveSettings pushes runtime-mutable MPV properties (ontop, hwdec) over IPC
// without interrupting active playback.
func (r *MPVRenderer) ApplyLiveSettings() {
	cfg := r.settings()
	_ = r.sendCommand([]any{"set_property", "ontop", cfg.PlayerOntop == 1})
	hwdec := "auto-safe"
	if cfg.PlayerHW == 0 {
		hwdec = "no"
	} else if len(BuildRTXMPVArgs(cfg, r.rtxScriptPath, runtime.GOOS, DetectRTXCapability())) > 0 {
		hwdec = "d3d11va"
	}
	_ = r.sendCommand([]any{"set_property", "hwdec", hwdec})
}

// FormatSeconds formats whole seconds into HH:MM:SS (or H:MM:SS) for UPnP.
func FormatSeconds(total int) string {
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func defaultIPCPath() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	suffix := hex.EncodeToString(b[:])
	if runtime.GOOS == "windows" {
		return `\\.\pipe\castdeck_mpv_` + suffix
	}
	return filepath.Join(os.TempDir(), "castdeck_mpv_"+suffix+".sock")
}
