package deps

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"castdeck/internal/airplay"
	"castdeck/internal/config"
	"castdeck/internal/procutil"
	"castdeck/internal/renderer"
)

const (
	mpvWindowsDownloadURL = "https://sourceforge.net/projects/mpv-player-windows/files/latest/download"
	mpvDarwinDownloadURL  = "https://laboratory.stolendata.net/~djinn/mpv_osx/"
	mpvLinuxDownloadURL   = "https://mpv.io/installation/"
	bonjourDownloadURL    = "https://support.apple.com/kb/DL999"
	uxplayReleasesURL     = "https://github.com/FDH2/UxPlay/releases"
	uxplayRepoURL         = "https://github.com/FDH2/UxPlay"
)

// DepStatus describes the presence and installation guidance of one runtime dependency.
type DepStatus struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Installed      bool   `json:"installed"`
	Path           string `json:"path,omitempty"`
	RequiredBy     string `json:"required_by"`
	Platform       string `json:"platform"`
	CanAutoInstall bool   `json:"can_auto_install"`
	InstallAction  string `json:"install_action"` // "none", "auto", "open_url", "command"
	InstallCmd     string `json:"install_cmd,omitempty"`
	DownloadURL    string `json:"download_url,omitempty"`
	HintZH         string `json:"hint_zh,omitempty"`
	HintEN         string `json:"hint_en,omitempty"`
}

// AirPlayDeps aggregates the platform-specific dependencies required for AirPlay.
type AirPlayDeps struct {
	Ready  bool      `json:"ready"`
	UxPlay DepStatus `json:"uxplay"`
	MDNS   DepStatus `json:"mdns"`
}

// EnvCheckResult is the full runtime environment inspection payload returned to the Web UI.
type EnvCheckResult struct {
	Platform string      `json:"platform"`
	MPV      DepStatus   `json:"mpv"`
	AirPlay  AirPlayDeps `json:"airplay"`
}

// InstallResult describes the outcome of a user-triggered dependency installation attempt.
type InstallResult struct {
	Installed   bool           `json:"installed"`
	Action      string         `json:"action"` // "installed", "open_url", "command"
	Path        string         `json:"path,omitempty"`
	DownloadURL string         `json:"download_url,omitempty"`
	InstallCmd  string         `json:"install_cmd,omitempty"`
	Message     string         `json:"message,omitempty"`
	Env         EnvCheckResult `json:"env"`
}

// CheckEnvironment inspects MPV and AirPlay dependencies on the current OS.
func CheckEnvironment(cfg *config.Settings, pluginsDir string) EnvCheckResult {
	return CheckEnvironmentForOS(cfg, pluginsDir, runtime.GOOS)
}

// CheckEnvironmentForOS inspects dependencies for a given target GOOS.
// When goos differs from runtime.GOOS (e.g. in unit tests), OS probes are skipped
// and platform-specific guidance metadata is still populated accurately.
func CheckEnvironmentForOS(cfg *config.Settings, pluginsDir, goos string) EnvCheckResult {
	if goos == "" {
		goos = runtime.GOOS
	}
	mpvStatus := CheckMPV("", goos)
	apDeps := CheckAirPlay(cfg, pluginsDir, goos)
	return EnvCheckResult{
		Platform: goos,
		MPV:      mpvStatus,
		AirPlay:  apDeps,
	}
}

// CheckMPV checks whether mpv is available and returns OS-specific installation metadata.
func CheckMPV(configured, goos string) DepStatus {
	if goos == "" {
		goos = runtime.GOOS
	}
	st := DepStatus{
		ID:         "mpv",
		Name:       "MPV",
		RequiredBy: "core",
		Platform:   goos,
	}
	if goos == runtime.GOOS {
		if bin, err := renderer.FindMPVBinary(configured); err == nil {
			st.Installed = true
			st.Path = bin
			st.InstallAction = "none"
			return st
		}
	}

	switch goos {
	case "windows":
		st.DownloadURL = mpvWindowsDownloadURL
		st.InstallCmd = "winget install --id=shinchiro.mpv -e"
		if goos == runtime.GOOS && hasWinget() {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
			st.HintZH = "未检测到 MPV 播放器，点击按钮可通过 winget 自动安装，或直接下载官方安装包。"
			st.HintEN = "MPV player was not found. Click to install automatically via winget or download the official build."
		} else {
			st.InstallAction = "open_url"
			st.HintZH = "未检测到 MPV 播放器，点击按钮将直接下载 Windows 版 MPV 安装包。"
			st.HintEN = "MPV player was not found. Click to download the Windows MPV package."
		}
	case "darwin":
		st.DownloadURL = mpvDarwinDownloadURL
		st.InstallCmd = "brew install mpv"
		if goos == runtime.GOOS && findBrew() != "" {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
			st.HintZH = "未检测到 MPV 播放器，点击按钮可通过 Homebrew 自动安装，或下载 macOS 版 MPV。"
			st.HintEN = "MPV player was not found. Click to install via Homebrew or download the macOS MPV build."
		} else {
			st.InstallAction = "open_url"
			st.HintZH = "未检测到 MPV 播放器，点击按钮将打开 macOS 版 MPV 下载页（也可使用 brew install mpv）。"
			st.HintEN = "MPV player was not found. Click to download MPV for macOS (or run brew install mpv)."
		}
	default: // linux
		pkgCmd := detectLinuxInstallCmd("mpv")
		st.DownloadURL = mpvLinuxDownloadURL
		st.InstallCmd = pkgCmd
		if goos == runtime.GOOS && os.Geteuid() == 0 {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
		} else {
			st.InstallAction = "command"
		}
		st.HintZH = fmt.Sprintf("未检测到 MPV 播放器，请在终端执行：%s", pkgCmd)
		st.HintEN = fmt.Sprintf("MPV player was not found. Install it with: %s", pkgCmd)
	}
	return st
}

// CheckAirPlay checks platform-specific AirPlay dependencies (mDNS service + UxPlay binary).
// macOS ships with mDNSResponder natively so mDNS is always satisfied on darwin;
// Linux requires avahi-daemon + uxplay; Windows requires Apple Bonjour + uxplay.exe.
func CheckAirPlay(cfg *config.Settings, pluginsDir, goos string) AirPlayDeps {
	if goos == "" {
		goos = runtime.GOOS
	}
	mdns := checkMDNS(goos)
	ux := checkUxPlay(cfg, pluginsDir, goos)
	return AirPlayDeps{
		Ready:  mdns.Installed && ux.Installed,
		UxPlay: ux,
		MDNS:   mdns,
	}
}

func checkMDNS(goos string) DepStatus {
	st := DepStatus{
		ID:         "mdns",
		Name:       "mDNS / Bonjour",
		RequiredBy: "airplay",
		Platform:   goos,
	}
	switch goos {
	case "darwin":
		st.Name = "mDNSResponder"
		st.Installed = true
		st.Path = "macOS built-in"
		st.InstallAction = "none"
		st.HintZH = "macOS 已原生内置 mDNSResponder，无需额外安装。"
		st.HintEN = "macOS includes mDNSResponder natively."
	case "windows":
		st.Name = "Apple Bonjour"
		st.DownloadURL = bonjourDownloadURL
		st.InstallAction = "open_url"
		if goos == runtime.GOOS {
			if p, ok := detectWindowsBonjour(); ok {
				st.Installed = true
				st.Path = p
				st.InstallAction = "none"
				return st
			}
		}
		st.HintZH = "Windows 缺少 Apple Bonjour 服务（mDNS 广播），请下载安装 Bonjour Print Services for Windows 后重启 CastDeck。"
		st.HintEN = "Apple Bonjour (mDNS) is missing on Windows. Download and install Bonjour Print Services for Windows, then restart CastDeck."
	default: // linux
		st.Name = "Avahi (avahi-daemon)"
		cmd := detectLinuxAvahiCmd()
		st.InstallCmd = cmd
		if goos == runtime.GOOS {
			if p, ok := detectLinuxAvahi(); ok {
				st.Installed = true
				st.Path = p
				st.InstallAction = "none"
				return st
			}
		}
		if goos == runtime.GOOS && os.Geteuid() == 0 {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
		} else {
			st.InstallAction = "command"
		}
		st.HintZH = fmt.Sprintf("Linux 缺少或未运行 avahi-daemon（mDNS 广播），请执行：%s", cmd)
		st.HintEN = fmt.Sprintf("avahi-daemon (mDNS) is not running on Linux. Run: %s", cmd)
	}
	return st
}

func checkUxPlay(cfg *config.Settings, pluginsDir, goos string) DepStatus {
	st := DepStatus{
		ID:         "uxplay",
		Name:       "UxPlay",
		RequiredBy: "airplay",
		Platform:   goos,
	}
	configured := ""
	if cfg != nil && cfg.Extra != nil {
		if v, ok := cfg.Extra["AirPlay_UxPlayPath"]; ok && v != nil {
			configured = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	airplayPluginDir := ""
	if strings.TrimSpace(pluginsDir) != "" {
		airplayPluginDir = filepath.Join(pluginsDir, "airplay")
	}
	if goos == runtime.GOOS {
		if bin, err := airplay.FindUxPlayBinaryInDir(configured, airplayPluginDir, goos); err == nil {
			st.Installed = true
			st.Path = bin
			st.InstallAction = "none"
			return st
		}
	}

	switch goos {
	case "darwin":
		st.DownloadURL = uxplayRepoURL
		st.InstallCmd = "brew install uxplay"
		if goos == runtime.GOOS && findBrew() != "" {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
			st.HintZH = "未检测到 uxplay，点击按钮可通过 Homebrew 自动安装。"
			st.HintEN = "uxplay was not found. Click to install via Homebrew."
		} else {
			st.InstallAction = "command"
			st.HintZH = "未检测到 uxplay，请执行 brew install uxplay 安装。"
			st.HintEN = "uxplay was not found. Install it with: brew install uxplay"
		}
	case "windows":
		st.DownloadURL = uxplayReleasesURL
		st.InstallCmd = `pacman -S --noconfirm mingw-w64-ucrt-x86_64-uxplay`
		if goos == runtime.GOOS && hasMSYS2Pacman() {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
			st.HintZH = "Windows 版插件不含 uxplay.exe，检测到本机已安装 MSYS2，点击可自动安装 UxPlay。"
			st.HintEN = "uxplay.exe is missing. MSYS2 was detected—click to install UxPlay automatically."
		} else {
			st.InstallAction = "open_url"
			st.HintZH = "Windows 缺少 uxplay.exe，请下载 Windows 版 UxPlay（或通过 MSYS2 安装）并放入插件目录或设置路径。"
			st.HintEN = "uxplay.exe is missing on Windows. Download UxPlay for Windows (or install via MSYS2) and place it in the plugin folder or configure its path."
		}
	default: // linux
		cmd := detectLinuxInstallCmd("uxplay")
		st.DownloadURL = uxplayRepoURL
		st.InstallCmd = cmd
		if goos == runtime.GOOS && os.Geteuid() == 0 {
			st.CanAutoInstall = true
			st.InstallAction = "auto"
		} else {
			st.InstallAction = "command"
		}
		st.HintZH = fmt.Sprintf("未检测到 uxplay，请执行：%s", cmd)
		st.HintEN = fmt.Sprintf("uxplay was not found. Install it with: %s", cmd)
	}
	return st
}

// InstallDependency attempts to auto-install a missing runtime dependency (mpv, uxplay, mdns)
// when supported on the current OS, or returns a direct download URL / command fallback.
func InstallDependency(ctx context.Context, depID string, cfg *config.Settings, pluginsDir string) InstallResult {
	id := strings.ToLower(strings.TrimSpace(depID))
	switch id {
	case "mpv":
		return installMPV(ctx, cfg, pluginsDir)
	case "uxplay":
		return installUxPlay(ctx, cfg, pluginsDir)
	case "mdns":
		return installMDNS(ctx, cfg, pluginsDir)
	default:
		return InstallResult{
			Installed: false,
			Action:    "none",
			Message:   fmt.Sprintf("unsupported dependency %q", depID),
			Env:       CheckEnvironment(cfg, pluginsDir),
		}
	}
}

func installMPV(ctx context.Context, cfg *config.Settings, pluginsDir string) InstallResult {
	cur := CheckMPV("", runtime.GOOS)
	if cur.Installed {
		return InstallResult{
			Installed: true,
			Action:    "installed",
			Path:      cur.Path,
			Message:   "MPV is already installed",
			Env:       CheckEnvironment(cfg, pluginsDir),
		}
	}

	switch runtime.GOOS {
	case "windows":
		if hasWinget() {
			cmd := exec.CommandContext(ctx, "winget", "install", "--id=shinchiro.mpv", "-e", "--accept-package-agreements", "--accept-source-agreements", "--silent")
			procutil.HideWindow(cmd)
			out, err := cmd.CombinedOutput()
			after := CheckMPV("", runtime.GOOS)
			if err == nil && after.Installed {
				return InstallResult{
					Installed: true,
					Action:    "installed",
					Path:      after.Path,
					Message:   "MPV installed via winget",
					Env:       CheckEnvironment(cfg, pluginsDir),
				}
			}
			return InstallResult{
				Installed:   after.Installed,
				Action:      "open_url",
				DownloadURL: mpvWindowsDownloadURL,
				InstallCmd:  cur.InstallCmd,
				Message:     summarizeExecError("winget install failed", err, out),
				Env:         CheckEnvironment(cfg, pluginsDir),
			}
		}
		return InstallResult{
			Installed:   false,
			Action:      "open_url",
			DownloadURL: mpvWindowsDownloadURL,
			InstallCmd:  cur.InstallCmd,
			Message:     "Opening official Windows MPV download",
			Env:         CheckEnvironment(cfg, pluginsDir),
		}

	case "darwin":
		if brew := findBrew(); brew != "" {
			cmd := exec.CommandContext(ctx, brew, "install", "mpv")
			out, err := cmd.CombinedOutput()
			after := CheckMPV("", runtime.GOOS)
			if err == nil && after.Installed {
				return InstallResult{
					Installed: true,
					Action:    "installed",
					Path:      after.Path,
					Message:   "MPV installed via Homebrew",
					Env:       CheckEnvironment(cfg, pluginsDir),
				}
			}
			return InstallResult{
				Installed:   after.Installed,
				Action:      "open_url",
				DownloadURL: mpvDarwinDownloadURL,
				InstallCmd:  cur.InstallCmd,
				Message:     summarizeExecError("brew install mpv failed", err, out),
				Env:         CheckEnvironment(cfg, pluginsDir),
			}
		}
		return InstallResult{
			Installed:   false,
			Action:      "open_url",
			DownloadURL: mpvDarwinDownloadURL,
			InstallCmd:  cur.InstallCmd,
			Message:     "Opening macOS MPV download page",
			Env:         CheckEnvironment(cfg, pluginsDir),
		}

	default: // linux
		if os.Geteuid() == 0 {
			if err := runLinuxPkgInstall(ctx, "mpv"); err == nil {
				after := CheckMPV("", runtime.GOOS)
				if after.Installed {
					return InstallResult{
						Installed: true,
						Action:    "installed",
						Path:      after.Path,
						Message:   "MPV installed",
						Env:       CheckEnvironment(cfg, pluginsDir),
					}
				}
			}
		}
		return InstallResult{
			Installed:   false,
			Action:      "command",
			DownloadURL: mpvLinuxDownloadURL,
			InstallCmd:  cur.InstallCmd,
			Message:     cur.HintZH,
			Env:         CheckEnvironment(cfg, pluginsDir),
		}
	}
}

func installUxPlay(ctx context.Context, cfg *config.Settings, pluginsDir string) InstallResult {
	cur := checkUxPlay(cfg, pluginsDir, runtime.GOOS)
	if cur.Installed {
		return InstallResult{
			Installed: true,
			Action:    "installed",
			Path:      cur.Path,
			Message:   "UxPlay is already installed",
			Env:       CheckEnvironment(cfg, pluginsDir),
		}
	}

	switch runtime.GOOS {
	case "darwin":
		if brew := findBrew(); brew != "" {
			cmd := exec.CommandContext(ctx, brew, "install", "uxplay")
			out, err := cmd.CombinedOutput()
			after := checkUxPlay(cfg, pluginsDir, runtime.GOOS)
			if err == nil && after.Installed {
				return InstallResult{
					Installed: true,
					Action:    "installed",
					Path:      after.Path,
					Message:   "UxPlay installed via Homebrew",
					Env:       CheckEnvironment(cfg, pluginsDir),
				}
			}
			return InstallResult{
				Installed:   after.Installed,
				Action:      "command",
				DownloadURL: uxplayRepoURL,
				InstallCmd:  cur.InstallCmd,
				Message:     summarizeExecError("brew install uxplay failed", err, out),
				Env:         CheckEnvironment(cfg, pluginsDir),
			}
		}
		return InstallResult{
			Installed:   false,
			Action:      "command",
			DownloadURL: uxplayRepoURL,
			InstallCmd:  cur.InstallCmd,
			Message:     cur.HintZH,
			Env:         CheckEnvironment(cfg, pluginsDir),
		}

	case "windows":
		if hasMSYS2Pacman() {
			cmd := exec.CommandContext(ctx, `C:\msys64\usr\bin\pacman.exe`, "-S", "--noconfirm", "mingw-w64-ucrt-x86_64-uxplay")
			procutil.HideWindow(cmd)
			out, err := cmd.CombinedOutput()
			after := checkUxPlay(cfg, pluginsDir, runtime.GOOS)
			if err == nil && after.Installed {
				return InstallResult{
					Installed: true,
					Action:    "installed",
					Path:      after.Path,
					Message:   "UxPlay installed via MSYS2",
					Env:       CheckEnvironment(cfg, pluginsDir),
				}
			}
			return InstallResult{
				Installed:   after.Installed,
				Action:      "open_url",
				DownloadURL: uxplayReleasesURL,
				InstallCmd:  cur.InstallCmd,
				Message:     summarizeExecError("MSYS2 pacman install failed", err, out),
				Env:         CheckEnvironment(cfg, pluginsDir),
			}
		}
		return InstallResult{
			Installed:   false,
			Action:      "open_url",
			DownloadURL: uxplayReleasesURL,
			InstallCmd:  cur.InstallCmd,
			Message:     cur.HintZH,
			Env:         CheckEnvironment(cfg, pluginsDir),
		}

	default: // linux
		if os.Geteuid() == 0 {
			if err := runLinuxPkgInstall(ctx, "uxplay"); err == nil {
				after := checkUxPlay(cfg, pluginsDir, runtime.GOOS)
				if after.Installed {
					return InstallResult{
						Installed: true,
						Action:    "installed",
						Path:      after.Path,
						Message:   "UxPlay installed",
						Env:       CheckEnvironment(cfg, pluginsDir),
					}
				}
			}
		}
		return InstallResult{
			Installed:   false,
			Action:      "command",
			DownloadURL: uxplayRepoURL,
			InstallCmd:  cur.InstallCmd,
			Message:     cur.HintZH,
			Env:         CheckEnvironment(cfg, pluginsDir),
		}
	}
}

func installMDNS(ctx context.Context, cfg *config.Settings, pluginsDir string) InstallResult {
	cur := checkMDNS(runtime.GOOS)
	if cur.Installed {
		return InstallResult{
			Installed: true,
			Action:    "installed",
			Path:      cur.Path,
			Message:   "mDNS is already available",
			Env:       CheckEnvironment(cfg, pluginsDir),
		}
	}
	if runtime.GOOS == "windows" {
		return InstallResult{
			Installed:   false,
			Action:      "open_url",
			DownloadURL: bonjourDownloadURL,
			Message:     cur.HintZH,
			Env:         CheckEnvironment(cfg, pluginsDir),
		}
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		if err := runLinuxPkgInstall(ctx, "avahi-daemon"); err == nil {
			_ = exec.CommandContext(ctx, "systemctl", "enable", "--now", "avahi-daemon").Run()
			after := checkMDNS(runtime.GOOS)
			if after.Installed {
				return InstallResult{
					Installed: true,
					Action:    "installed",
					Path:      after.Path,
					Message:   "avahi-daemon installed and started",
					Env:       CheckEnvironment(cfg, pluginsDir),
				}
			}
		}
	}
	return InstallResult{
		Installed:  false,
		Action:     "command",
		InstallCmd: cur.InstallCmd,
		Message:    cur.HintZH,
		Env:        CheckEnvironment(cfg, pluginsDir),
	}
}

func detectWindowsBonjour() (string, bool) {
	candidates := []string{
		`C:\Program Files\Bonjour\mDNSResponder.exe`,
		`C:\Program Files (x86)\Bonjour\mDNSResponder.exe`,
		`C:\Windows\System32\dnssd.dll`,
		`C:\Windows\SysWOW64\dnssd.dll`,
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	cmd := exec.Command("sc", "query", "Bonjour Service")
	procutil.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err == nil {
		if strings.Contains(strings.ToUpper(string(out)), "RUNNING") {
			return "Bonjour Service", true
		}
	}
	return "", false
}

func detectLinuxAvahi() (string, bool) {
	for _, pidPath := range []string{"/run/avahi-daemon/pid", "/var/run/avahi-daemon/pid"} {
		if st, err := os.Stat(pidPath); err == nil && !st.IsDir() {
			return "avahi-daemon (running)", true
		}
	}
	if err := exec.Command("systemctl", "is-active", "--quiet", "avahi-daemon").Run(); err == nil {
		return "avahi-daemon (active)", true
	}
	return "", false
}

func findBrew() string {
	if p, err := exec.LookPath("brew"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func hasWinget() bool {
	_, err := exec.LookPath("winget")
	return err == nil
}

func hasMSYS2Pacman() bool {
	st, err := os.Stat(`C:\msys64\usr\bin\pacman.exe`)
	return err == nil && !st.IsDir()
}

func detectLinuxInstallCmd(pkg string) string {
	if _, err := exec.LookPath("apt-get"); err == nil {
		return "sudo apt update && sudo apt install -y " + pkg
	}
	if _, err := exec.LookPath("dnf"); err == nil {
		return "sudo dnf install -y " + pkg
	}
	if _, err := exec.LookPath("pacman"); err == nil {
		return "sudo pacman -S --noconfirm " + pkg
	}
	return "sudo apt install -y " + pkg
}

func detectLinuxAvahiCmd() string {
	if _, err := exec.LookPath("dnf"); err == nil {
		return "sudo dnf install -y avahi && sudo systemctl enable --now avahi-daemon"
	}
	if _, err := exec.LookPath("pacman"); err == nil {
		return "sudo pacman -S --noconfirm avahi && sudo systemctl enable --now avahi-daemon"
	}
	return "sudo apt install -y avahi-daemon && sudo systemctl enable --now avahi-daemon"
}

func runLinuxPkgInstall(ctx context.Context, pkg string) error {
	if _, err := exec.LookPath("apt-get"); err == nil {
		return exec.CommandContext(ctx, "apt-get", "install", "-y", pkg).Run()
	}
	if _, err := exec.LookPath("dnf"); err == nil {
		return exec.CommandContext(ctx, "dnf", "install", "-y", pkg).Run()
	}
	if _, err := exec.LookPath("pacman"); err == nil {
		return exec.CommandContext(ctx, "pacman", "-S", "--noconfirm", pkg).Run()
	}
	return fmt.Errorf("no supported Linux package manager found")
}

func summarizeExecError(prefix string, err error, out []byte) string {
	msg := strings.TrimSpace(string(out))
	if len(msg) > 200 {
		msg = msg[len(msg)-200:]
	}
	if msg != "" {
		return fmt.Sprintf("%s: %s", prefix, msg)
	}
	if err != nil {
		return fmt.Sprintf("%s: %v", prefix, err)
	}
	return prefix
}
