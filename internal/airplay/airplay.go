package airplay

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/procutil"
)

const (
	maxConsecutiveFailures = 3
	quickExitDuration      = 5 * time.Second
	restartBackoff         = 2 * time.Second
	windowRecycleDelay     = 1200 * time.Millisecond
	networkWatchInterval   = 5 * time.Second
)

var (
	DefaultPortCandidates = []int{7200, 7210, 7220, 7300, 7400}
	macPattern            = regexp.MustCompile(`^[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}$`)
)

// Event represents a high-level uxplay runtime log event.
type Event string

const (
	EventNone               Event = ""
	EventConnected          Event = "connected"
	EventDisconnected       Event = "disconnected"
	EventMirrorConnected    Event = "mirror_connected"
	EventMirrorDisconnected Event = "mirror_disconnected"
	EventWindowClosed       Event = "window_closed"
)

// Companion supervises an external uxplay process alongside the primary protocol.
type Companion struct {
	cfg    *config.Settings
	logger *slog.Logger

	mu           sync.Mutex
	currentCmd   *exec.Cmd
	recycleFlag  bool
	mirrorSeen   bool
	recycleTimer *time.Timer
}

// NewCompanion creates a Go AirPlay/UxPlay companion supervisor.
func NewCompanion(cfg *config.Settings, logger *slog.Logger) *Companion {
	if logger == nil {
		logger = slog.Default()
	}
	return &Companion{cfg: cfg, logger: logger}
}

func (c *Companion) Name() string           { return "AirPlay" }
func (c *Companion) SupportsParallel() bool { return true }

// Stop is a no-op when lifecycle is managed via Start(ctx) cancellation.
func (c *Companion) Stop() error {
	c.cancelRecycleTimer()
	c.terminateCurrent()
	return nil
}

// FindUxPlayBinary locates the uxplay binary across config, env, executable dir, PATH, and standard paths.
func FindUxPlayBinary(configured string, goos string) (string, error) {
	pluginDir := ""
	if exe, err := os.Executable(); err == nil && exe != "" {
		pluginDir = filepath.Dir(exe)
	}
	return FindUxPlayBinaryInDir(configured, pluginDir, goos)
}

// FindUxPlayBinaryInDir locates uxplay, also checking a plugin directory (e.g. <cfgDir>/plugins/airplay)
// for bundled UxPlay.app or uxplay(.exe) binaries.
func FindUxPlayBinaryInDir(configured, pluginDir, goos string) (string, error) {
	if goos == "" {
		goos = runtime.GOOS
	}
	for _, candidate := range []string{strings.TrimSpace(configured), strings.TrimSpace(os.Getenv("UXPLAY_PATH"))} {
		if candidate != "" {
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	}
	if strings.TrimSpace(pluginDir) != "" {
		var localCandidates []string
		switch goos {
		case "windows":
			localCandidates = []string{
				filepath.Join(pluginDir, "uxplay.exe"),
				filepath.Join(pluginDir, "uxplay", "uxplay.exe"),
			}
		case "darwin":
			localCandidates = []string{
				filepath.Join(pluginDir, "UxPlay.app", "Contents", "MacOS", "uxplay"),
				filepath.Join(pluginDir, "uxplay"),
			}
		default:
			localCandidates = []string{filepath.Join(pluginDir, "uxplay")}
		}
		for _, p := range localCandidates {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath("uxplay"); err == nil {
		return p, nil
	}
	var paths []string
	switch goos {
	case "darwin":
		paths = []string{"/opt/homebrew/bin/uxplay", "/usr/local/bin/uxplay", "/opt/local/bin/uxplay"}
	case "windows":
		paths = []string{`C:\msys64\ucrt64\bin\uxplay.exe`, `C:\msys64\mingw64\bin\uxplay.exe`}
		if lad := os.Getenv("LOCALAPPDATA"); lad != "" {
			paths = append(paths, filepath.Join(lad, "Programs", "UxPlay", "uxplay.exe"))
		}
		if pf := os.Getenv("PROGRAMFILES"); pf != "" {
			paths = append(paths, filepath.Join(pf, "UxPlay", "uxplay.exe"))
		}
	default:
		paths = []string{"/usr/bin/uxplay", "/usr/local/bin/uxplay", "/snap/bin/uxplay"}
	}
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("uxplay binary not found in PATH or standard locations")
}

// IsValidMAC checks whether s is a colon-separated 6-octet MAC address.
func IsValidMAC(s string) bool {
	return macPattern.MatchString(strings.TrimSpace(s))
}

// DeriveLocalMAC produces a stable locally-administered unicast MAC distinct from host NIC.
func DeriveLocalMAC(seed string) string {
	if strings.TrimSpace(seed) == "" {
		seed = "CastDeck AirPlay"
	}
	sum := sha256.Sum256([]byte("castdeck-airplay:" + seed))
	first := (sum[0] | 0x02) & 0xfe
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", first, sum[1], sum[2], sum[3], sum[4], sum[5])
}

// IsPortBlockAvailable verifies that count consecutive TCP and UDP ports starting at base are free.
func IsPortBlockAvailable(base int, count int) bool {
	var closers []func() error
	defer func() {
		for _, closeFn := range closers {
			_ = closeFn()
		}
	}()
	for offset := 0; offset < count; offset++ {
		port := base + offset
		tcpLn, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			return false
		}
		closers = append(closers, tcpLn.Close)
		udpConn, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			return false
		}
		closers = append(closers, udpConn.Close)
	}
	return true
}

// FindFreePortBlock returns the first available 3-port TCP/UDP block avoiding macOS 7000/7100.
func FindFreePortBlock(candidates []int, exclude map[int]bool) (int, bool) {
	if len(candidates) == 0 {
		candidates = DefaultPortCandidates
	}
	for _, p := range candidates {
		if exclude[p] {
			continue
		}
		if IsPortBlockAvailable(p, 3) {
			return p, true
		}
	}
	for _, p := range candidates {
		if !exclude[p] {
			return p, true
		}
	}
	return 0, false
}

// BuildUxPlayArgs builds uxplay CLI arguments from CastDeck settings.
func BuildUxPlayArgs(cfg *config.Settings, enableHLS, enableNoFreeze bool, port int, goos string) []string {
	if goos == "" {
		goos = runtime.GOOS
	}
	extra := cfg.Extra
	extraArgs := parseExtraArgs(extra["AirPlay_ExtraArgs"])

	deviceName := sanitizeDeviceName(stringSetting(extra, "AirPlay_DeviceName", cfg.DLNAFriendlyName))
	args := []string{"-n", deviceName}

	if boolSetting(extra, "AirPlay_NoHostname", true) {
		args = append(args, "-nh")
	}

	if !slices.Contains(extraArgs, "-m") {
		if customMAC := stringSetting(extra, "AirPlay_MAC", ""); IsValidMAC(customMAC) {
			args = append(args, "-m", strings.ToLower(customMAC))
		} else if boolSetting(extra, "AirPlay_DistinctMAC", goos == "darwin") {
			args = append(args, "-m", DeriveLocalMAC(deviceName))
		}
	}

	if !slices.Contains(extraArgs, "-p") && port >= 1024 && port <= 65533 {
		args = append(args, "-p", strconv.Itoa(port))
	}

	if enableHLS {
		args = append(args, "-hls")
	}
	if boolSetting(extra, "AirPlay_NoHold", true) {
		args = append(args, "-nohold")
	}
	if enableNoFreeze {
		args = append(args, "-nofreeze")
	}

	fps := intSetting(extra, "AirPlay_FPS", 60)
	if fps > 0 && fps < 256 {
		args = append(args, "-fps", strconv.Itoa(fps))
	}

	defaultVsync := ""
	if goos == "darwin" {
		defaultVsync = "no"
	}
	vsync := stringSetting(extra, "AirPlay_Vsync", defaultVsync)
	if vsync != "" && !strings.EqualFold(vsync, "default") {
		args = append(args, "-vsync", vsync)
	}

	if vs := stringSetting(extra, "AirPlay_VideoSink", ""); vs != "" {
		args = append(args, "-vs", vs)
	}
	if res := stringSetting(extra, "AirPlay_Resolution", ""); res != "" {
		args = append(args, "-s", res)
	}

	args = append(args, extraArgs...)
	return args
}

// ParseEvent classifies a uxplay output line into a high-level connection/window event.
func ParseEvent(line string) Event {
	lower := strings.ToLower(strings.TrimSpace(line))
	if lower == "" {
		return EventNone
	}
	if strings.Contains(lower, "output window was closed") ||
		strings.Contains(lower, "window was closed") ||
		strings.Contains(lower, "no video renderer") ||
		strings.Contains(lower, "gstreamer error (video)") {
		return EventWindowClosed
	}
	if strings.Contains(lower, "starting mirroring") || strings.Contains(lower, "raop_rtp_mirror starting") {
		return EventMirrorConnected
	}
	if strings.Contains(lower, "stopping mirroring") || strings.Contains(lower, "raop_rtp_mirror stopping") {
		return EventMirrorDisconnected
	}
	if strings.Contains(lower, "connection closed") || strings.Contains(lower, "client disconnected") {
		return EventDisconnected
	}
	if strings.Contains(lower, "accepted") && strings.Contains(lower, "client") {
		return EventConnected
	}
	return EventNone
}

// OutputIndicatesUnsupportedOption detects older uxplay builds rejecting a CLI flag.
func OutputIndicatesUnsupportedOption(lines []string, option string) bool {
	joined := strings.ToLower(strings.Join(lines, "\n"))
	opt := strings.ToLower(option)
	bare := strings.TrimPrefix(opt, "-")
	if !strings.Contains(joined, opt) && !strings.Contains(joined, bare) {
		return false
	}
	for _, marker := range []string{"unknown option", "unrecognized option", "invalid option", "usage:"} {
		if strings.Contains(joined, marker) {
			return true
		}
	}
	return false
}

// OutputIndicatesPortConflict detects socket bind errors in uxplay output.
func OutputIndicatesPortConflict(lines []string) bool {
	joined := strings.ToLower(strings.Join(lines, "\n"))
	for _, token := range []string{"address already in use", "bind failed", "failed to bind", "cannot bind", "error binding"} {
		if strings.Contains(joined, token) {
			return true
		}
	}
	return false
}

// Start runs the uxplay supervisor loop and network-change watcher until ctx is canceled.
func (c *Companion) Start(ctx context.Context) error {
	bin, err := FindUxPlayBinary(stringSetting(c.cfg.Extra, "AirPlay_UxPlayPath", ""), runtime.GOOS)
	if err != nil {
		c.logger.Warn("airplay companion skipped", "err", err)
		return nil
	}

	go c.watchNetworkChanges(ctx)

	if runtime.GOOS == "darwin" && darwinUxPlayAccessoryDylib() == "" {
		c.logger.Warn("airplay accessory dylib missing; uxplay will show a Dock icon")
	}

	enableHLS := boolSetting(c.cfg.Extra, "AirPlay_EnableHLS", true)
	enableNoFreeze := boolSetting(c.cfg.Extra, "AirPlay_NoFreeze", true)
	autoRecycle := boolSetting(c.cfg.Extra, "AirPlay_AutoRestartOnClose", runtime.GOOS == "darwin")
	hlsFallbackUsed := false
	nofreezeFallbackUsed := false
	failedPorts := map[int]bool{}
	failures := 0

	for ctx.Err() == nil {
		c.mu.Lock()
		c.recycleFlag = false
		c.mirrorSeen = false
		c.mu.Unlock()
		c.cancelRecycleTimer()

		port, isAutoPort := c.resolvePort(failedPorts)
		args := BuildUxPlayArgs(c.cfg, enableHLS, enableNoFreeze, port, runtime.GOOS)
		launchBin := bin
		if runtime.GOOS == "darwin" {
			launchBin = uxplayDarwinLaunchTarget(bin, os.Executable)
		}
		c.logger.Info("starting uxplay", "bin", launchBin, "port", port, "args", args)

		cmd := exec.CommandContext(ctx, launchBin, args...)
		procutil.NoConsoleWindow(cmd)
		cmd.Env = buildUxPlayEnv()
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		cmd.Stderr = cmd.Stdout

		startTime := time.Now()
		if err := cmd.Start(); err != nil {
			c.logger.Error("failed to launch uxplay", "err", err)
			return err
		}

		c.mu.Lock()
		c.currentCmd = cmd
		c.mu.Unlock()

		var recent []string
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			c.logger.Debug("uxplay", "line", line)
			c.handleLine(line, autoRecycle)
			recent = append(recent, line)
			if len(recent) > 30 {
				recent = recent[1:]
			}
		}

		_ = cmd.Wait()
		c.cancelRecycleTimer()

		c.mu.Lock()
		if c.currentCmd == cmd {
			c.currentCmd = nil
		}
		recycled := c.recycleFlag
		c.recycleFlag = false
		c.mu.Unlock()

		if ctx.Err() != nil {
			return nil
		}
		if recycled {
			failures = 0
			c.logger.Info("uxplay recycled cleanly")
			continue
		}

		runtimeDur := time.Since(startTime)
		if enableHLS && !hlsFallbackUsed && runtimeDur < quickExitDuration && OutputIndicatesUnsupportedOption(recent, "-hls") {
			c.logger.Warn("uxplay does not support -hls; retrying without -hls")
			enableHLS = false
			hlsFallbackUsed = true
			continue
		}
		if enableNoFreeze && !nofreezeFallbackUsed && runtimeDur < quickExitDuration && OutputIndicatesUnsupportedOption(recent, "-nofreeze") {
			c.logger.Warn("uxplay does not support -nofreeze; retrying without -nofreeze")
			enableNoFreeze = false
			nofreezeFallbackUsed = true
			continue
		}
		if OutputIndicatesPortConflict(recent) {
			if isAutoPort && port > 0 {
				failedPorts[port] = true
				if _, ok := FindFreePortBlock(DefaultPortCandidates, failedPorts); ok {
					c.logger.Warn("airplay port conflicted; retrying next free port block", "port", port)
					continue
				}
			}
			c.logger.Error("airplay port conflict; stopping retries", "port", port)
			return nil
		}

		if runtimeDur < quickExitDuration {
			failures++
		} else {
			failures = 1
		}
		if failures >= maxConsecutiveFailures {
			c.logger.Error("uxplay failed repeatedly; stopping retries")
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(restartBackoff):
		}
	}
	return nil
}

func (c *Companion) handleLine(line string, autoRecycle bool) {
	switch ParseEvent(line) {
	case EventMirrorConnected:
		c.mu.Lock()
		c.mirrorSeen = true
		c.mu.Unlock()
		c.cancelRecycleTimer()
		c.logger.Info("airplay mirror connected")
	case EventWindowClosed:
		c.logger.Info("airplay video window closed")
		if autoRecycle {
			c.requestRecycle("video window closed")
		}
	case EventMirrorDisconnected:
		c.logger.Info("airplay mirror disconnected")
		if autoRecycle {
			c.scheduleRecycle("mirror session stopped")
		}
	case EventDisconnected:
		c.mu.Lock()
		seen := c.mirrorSeen
		c.mu.Unlock()
		if autoRecycle && seen {
			c.scheduleRecycle("mirror client disconnected")
		}
	}
}

func (c *Companion) watchNetworkChanges(ctx context.Context) {
	last := strings.Join(config.ActiveLANIPv4Addresses(c.cfg.BlockedInterfaces), ",")
	ticker := time.NewTicker(networkWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			curr := strings.Join(config.ActiveLANIPv4Addresses(c.cfg.BlockedInterfaces), ",")
			if curr != last {
				c.logger.Info("airplay detected LAN IP change", "from", last, "to", curr)
				last = curr
				if curr != "" {
					c.requestRecycle("network IP changed")
				}
			}
		}
	}
}

func (c *Companion) resolvePort(failed map[int]bool) (int, bool) {
	extraArgs := parseExtraArgs(c.cfg.Extra["AirPlay_ExtraArgs"])
	if slices.Contains(extraArgs, "-p") {
		return 0, false
	}
	raw := c.cfg.Extra["AirPlay_Port"]
	if raw != nil {
		s := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
		if s == "0" || s == "dynamic" || s == "random" || s == "off" {
			return 0, false
		}
		if p, err := strconv.Atoi(s); err == nil && p >= 1024 && p <= 65533 {
			return p, false
		}
	}
	p, ok := FindFreePortBlock(DefaultPortCandidates, failed)
	return p, ok
}

func (c *Companion) requestRecycle(reason string) {
	c.logger.Info("recycling uxplay", "reason", reason)
	c.mu.Lock()
	c.recycleFlag = true
	c.mu.Unlock()
	c.terminateCurrent()
}

func (c *Companion) scheduleRecycle(reason string) {
	c.cancelRecycleTimer()
	timer := time.AfterFunc(windowRecycleDelay, func() {
		c.requestRecycle(reason)
	})
	c.mu.Lock()
	c.recycleTimer = timer
	c.mu.Unlock()
}

func (c *Companion) cancelRecycleTimer() {
	c.mu.Lock()
	timer := c.recycleTimer
	c.recycleTimer = nil
	c.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
}

func (c *Companion) terminateCurrent() {
	c.mu.Lock()
	cmd := c.currentCmd
	c.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func buildUxPlayEnv() []string {
	env := os.Environ()
	hasLocale := false
	for _, kv := range env {
		for _, key := range []string{"LANGUAGE=", "LC_ALL=", "LC_MESSAGES=", "LANG="} {
			if strings.HasPrefix(kv, key) && len(kv) > len(key) {
				hasLocale = true
				break
			}
		}
	}
	if !hasLocale {
		env = append(env, "LANG=en_US.UTF-8")
	}
	// uxplay is a bare binary with no .app bundle, so AppKit registers it as a
	// Foreground app and macOS draws a generic "exec" tile in the Dock. The
	// injected dylib forces NSApplicationActivationPolicyAccessory: no Dock
	// icon and no focus stealing, while the mirror window still works.
	if dylib := darwinUxPlayAccessoryDylib(); dylib != "" && !hasEnvKey(env, "DYLD_INSERT_LIBRARIES") {
		env = append(env, "DYLD_INSERT_LIBRARIES="+dylib)
	}
	return env
}

func hasEnvKey(env []string, key string) bool {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return true
		}
	}
	return false
}

// uxplayDarwinLaunchTarget returns the binary to execute for uxplay on macOS.
// If a hidden LSUIElement wrapper app (Contents/Helpers/UxPlay.app) ships next
// to the main executable, launching through its MacOS/uxplay avoids uxplay
// registering as a Foreground app (which would show a generic "exec" Dock icon).
func uxplayDarwinLaunchTarget(resolvedBin string, executableFn func() (string, error)) string {
	exe, err := executableFn()
	if err == nil && exe != "" {
		candidates := []string{
			filepath.Join(filepath.Dir(exe), "UxPlay.app", "Contents", "MacOS", "uxplay"),
			filepath.Join(filepath.Dir(exe), "..", "Helpers", "UxPlay.app", "Contents", "MacOS", "uxplay"),
		}
		for _, wrapper := range candidates {
			if _, statErr := os.Stat(wrapper); statErr == nil {
				return wrapper
			}
		}
	}
	return resolvedBin
}

func sanitizeDeviceName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= ' ' && r != 0x7f {
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "CastDeck AirPlay"
	}
	return out
}

func parseExtraArgs(raw any) []string {
	switch v := raw.(type) {
	case string:
		return strings.Fields(v)
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func stringSetting(m map[string]any, key, def string) string {
	if m == nil {
		return def
	}
	if v, ok := m[key]; ok && v != nil {
		if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
			return s
		}
	}
	return def
}

func boolSetting(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case string:
		return !strings.EqualFold(strings.TrimSpace(x), "false") && strings.TrimSpace(x) != "0"
	default:
		return def
	}
}

func intSetting(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n
		}
	}
	return def
}
