package renderer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/state"
)

// iinaBundleID is IINA's macOS bundle identifier, used to activate the app.
const iinaBundleID = "com.colliderli.iina"

// IINARenderer controls macOS IINA via iina-cli and its underlying mpv JSON IPC socket.
type IINARenderer struct {
	*MPVRenderer

	iinaMu  sync.Mutex
	started bool
	runCtx  context.Context
	runStop context.CancelFunc
}

// NewIINARenderer creates an IINA-backed Renderer reusing MPV JSON IPC handling.
func NewIINARenderer(cfgStore *config.Store, configDir string, store *state.Store, logger *slog.Logger) *IINARenderer {
	if logger == nil {
		logger = slog.Default()
	}
	r := &IINARenderer{
		MPVRenderer: NewMPVRenderer(cfgStore, configDir, "iina-cli", store, logger),
	}
	r.onFileLoaded = r.raisePlayerWindow
	return r
}

func (r *IINARenderer) Name() string { return "IINA" }

// FindIINABinary locates iina-cli from config, PATH, or standard macOS Applications folders.
func FindIINABinary(configured string) (string, error) {
	candidates := []string{}
	if strings.TrimSpace(configured) != "" {
		candidates = append(candidates, strings.TrimSpace(configured))
	}
	if p, err := exec.LookPath("iina-cli"); err == nil {
		candidates = append(candidates, p)
	}
	home, _ := os.UserHomeDir()
	candidates = append(candidates,
		"/Applications/IINA.app/Contents/MacOS/iina-cli",
		filepath.Join(home, "Applications/IINA.app/Contents/MacOS/iina-cli"),
	)
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("iina-cli not found; install IINA.app or set IINA_Path")
}

func (r *IINARenderer) Start(ctx context.Context) error {
	r.iinaMu.Lock()
	r.runCtx, r.runStop = context.WithCancel(ctx)
	r.iinaMu.Unlock()
	return nil
}

func (r *IINARenderer) Stop() error {
	_ = r.StopPlayback()
	r.iinaMu.Lock()
	if r.runStop != nil {
		r.runStop()
	}
	r.iinaMu.Unlock()
	return nil
}

func (r *IINARenderer) StopPlayback() error {
	_ = r.sendCommand([]any{"quit"})
	r.iinaMu.Lock()
	r.started = false
	r.iinaMu.Unlock()

	r.mu.Lock()
	cancel := r.cancel
	proc := r.proc
	conn := r.conn
	r.proc = nil
	r.conn = nil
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
	r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	return nil
}

// BuildIINAArgs builds the iina-cli command-line arguments.
// --no-stdin is required when iina-cli is spawned as a subprocess whose stdin is
// /dev/null or a pipe; otherwise iina-cli tries to read media from stdin and
// fails with "Cannot open file or stream!".
// Note: in iina-cli syntax (`iina-cli [arguments] [files] [-- mpv_option ...]`),
// `--` introduces raw mpv options rather than files, so mediaURL must appear
// directly without a preceding `--`.
func BuildIINAArgs(ipcPath string, startSec int, mediaURL string) []string {
	args := []string{
		"--no-stdin",
		"--keep-running",
		"--mpv-input-ipc-server=" + ipcPath,
	}
	if startSec > 0 {
		args = append(args, fmt.Sprintf("--mpv-start=%d", startSec))
	}
	args = append(args, mediaURL)
	return args
}

// raisePlayerWindow brings the IINA window to the front so a cast is not hidden
// behind whatever the user was doing (e.g. a browser). IINA is launched as a
// subprocess, so macOS does not auto-activate it; `open -b <bundle>` re-activates
// the running app without needing any accessibility permission. When the user has
// enabled "always on top" we additionally raise the window to the floating level
// via System Events (best effort; this path requires accessibility permission).
func (r *IINARenderer) raisePlayerWindow() {
	if runtime.GOOS != "darwin" {
		return
	}
	_ = exec.Command("open", "-b", iinaBundleID).Start()
	if r.settings().PlayerOntop != 1 {
		return
	}
	script := `tell application "System Events"
	if exists (process "IINA") then
		tell process "IINA"
			set frontmost to true
			try
				repeat with w in windows
					perform action "AXRaise" of w
				end repeat
			end try
		end tell
	end if
end tell`
	_ = exec.Command("osascript", "-e", script).Start()
}

func (r *IINARenderer) SetMediaTitle(title string) error {
	if strings.TrimSpace(title) == "" {
		return nil
	}
	r.deferOnFileLoaded("title", func() {
		_ = r.sendCommand([]any{"set_property", "title", title})
	})
	return nil
}

func (r *IINARenderer) SetSpeed(speed float64) error {
	r.deferOnFileLoaded("speed", func() {
		_ = r.sendCommand([]any{"set_property", "speed", speed})
	})
	return nil
}

func (r *IINARenderer) SetMediaURL(mediaURL string, start string) error {
	startSec := parseStartSeconds(start)
	r.iinaMu.Lock()
	alreadyStarted := r.started
	parentCtx := r.runCtx
	r.iinaMu.Unlock()

	if alreadyStarted {
		r.mu.Lock()
		procAlive := r.proc != nil && r.proc.ProcessState == nil && r.conn != nil
		r.mu.Unlock()
		if procAlive {
			r.mu.Lock()
			r.fileLoaded = false
			r.mu.Unlock()
			if startSec > 0 {
				r.deferOnFileLoaded("start_seek", func() {
					_ = r.sendCommand([]any{"seek", startSec, "absolute"})
				})
			}
			if err := r.sendCommand([]any{"loadfile", mediaURL, "replace"}); err == nil {
				return nil
			}
		}
	}

	_ = r.StopPlayback()
	configured, _ := r.settings().Extra["IINA_Path"].(string)
	bin, err := FindIINABinary(configured)
	if err != nil {
		return err
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ipcCtx, cancel := context.WithCancel(parentCtx)
	cleanupMPVIPCPath(r.ipcPath)

	args := BuildIINAArgs(r.ipcPath, startSec, mediaURL)
	if r.settings().PlayerOntop == 1 {
		// Keep the window above normal windows (e.g. a browser) for the whole
		// session, matching the "always on top" setting.
		args = append(args, "--mpv-ontop=yes")
	}
	cmd := exec.CommandContext(ipcCtx, bin, args...)
	if err := cmd.Start(); err != nil {
		cancel()
		return err
	}

	r.mu.Lock()
	r.cancel = cancel
	r.proc = cmd
	r.fileLoaded = false
	r.mu.Unlock()

	r.iinaMu.Lock()
	r.started = true
	r.iinaMu.Unlock()

	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		_ = cmd.Wait()
		r.iinaMu.Lock()
		r.started = false
		r.iinaMu.Unlock()
		r.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
	}()
	go func() {
		defer r.wg.Done()
		for ipcCtx.Err() == nil {
			conn, err := dialMPVIPC(r.ipcPath)
			if err != nil {
				select {
				case <-ipcCtx.Done():
					return
				case <-time.After(350 * time.Millisecond):
					continue
				}
			}
			r.attachIPCConn(ipcCtx, conn)
			return
		}
	}()
	return nil
}

func parseStartSeconds(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
		return n
	}
	parts := strings.Split(raw, ":")
	if len(parts) == 3 {
		h, _ := strconv.Atoi(parts[0])
		m, _ := strconv.Atoi(parts[1])
		s, _ := strconv.Atoi(parts[2])
		if h >= 0 && m >= 0 && s >= 0 {
			return h*3600 + m*60 + s
		}
	}
	return 0
}
