package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"castdeck/internal/autostart"
	"castdeck/internal/config"
	"castdeck/internal/pluginmgr"
	"castdeck/internal/pluginrpc"
	"castdeck/internal/protocol"
	"castdeck/internal/renderer"
	"castdeck/internal/server"
	"castdeck/internal/ssdp"
	"castdeck/internal/state"
	"castdeck/internal/updater"
)

type trayMenuState struct {
	HeaderTitle      string   `json:"header_title"`
	AddrLine         string   `json:"addr_line"`
	AddrList         []string `json:"addr_list"`
	Language         string   `json:"language"`
	IsEN             bool     `json:"is_en"`
	ActiveRenderer   string   `json:"active_renderer"`
	Renderers        []string `json:"renderers"`
	Protocols        []string `json:"protocols"`
	EnabledProtocols []string `json:"enabled_protocols"`
	PlayerPosition   int      `json:"player_position"`
	PlayerSize       int      `json:"player_size"`
	PlayerHW         bool     `json:"player_hw"`
	PlayerOntop      bool     `json:"player_ontop"`
	RTXVideoVSR      bool     `json:"rtx_video_vsr"`
	RTXVideoHDR      bool     `json:"rtx_video_hdr"`
	MenubarIcon      int      `json:"menubar_icon"`
	StartAtLogin     bool     `json:"start_at_login"`
	CheckUpdate      bool     `json:"check_update"`
}

func shouldEnableDLNA(cfg *config.Settings) bool {
	for _, p := range cfg.EnabledProtocols() {
		if strings.EqualFold(p, "DLNA") || strings.Contains(strings.ToLower(p), "dlna") {
			return true
		}
	}
	return false
}

func shouldEnableAirPlay(cfg *config.Settings, flagEnabled bool) bool {
	if flagEnabled {
		return true
	}
	for _, p := range cfg.EnabledProtocols() {
		if strings.Contains(strings.ToLower(p), "airplay") {
			return true
		}
	}
	return false
}

func shouldEnableNVA(cfg *config.Settings, flagEnabled bool) bool {
	if flagEnabled {
		return true
	}
	for _, p := range cfg.EnabledProtocols() {
		l := strings.ToLower(p)
		if strings.Contains(l, "bilibili") || strings.Contains(l, "nva") || strings.Contains(p, "哔哩哔哩") {
			return true
		}
	}
	return false
}

func buildRendererByName(name string, cfgStore *config.Store, cfgPath, cfgDir, mpvBin string, pm *pluginmgr.Manager, store *state.Store, logger *slog.Logger, dryRun bool) renderer.Renderer {
	if dryRun {
		return renderer.NewNoopRenderer(store, logger)
	}
	trimmed := strings.TrimSpace(name)
	if trimmed != "" && !strings.EqualFold(trimmed, "MPV") && pm != nil {
		if mf, binPath := pm.FindInstalled(trimmed); mf != nil && mf.Type == "renderer" && binPath != "" {
			return pluginrpc.NewRemoteRenderer(mf.Title, binPath, cfgPath, cfgDir, mpvBin, store, logger)
		}
		logger.Warn("renderer plugin not installed on disk, falling back to MPV", "renderer", trimmed)
	}
	return renderer.NewMPVRenderer(cfgStore, cfgDir, mpvBin, store, logger)
}

func openBrowserURL(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}

func openDirectory(dir string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", dir).Start()
	case "windows":
		return exec.Command("explorer", dir).Start()
	default:
		return exec.Command("xdg-open", dir).Start()
	}
}

func main() {
	var (
		flagPort    = flag.Int("port", -1, "HTTP server port (0 = auto, overrides config)")
		flagName    = flag.String("name", "", "DLNA friendly name (overrides config)")
		flagConfig  = flag.String("config", "", "Path to castdeck_setting.json")
		flagMPV     = flag.String("mpv", "mpv", "Path to mpv executable")
		flagAirPlay = flag.Bool("airplay", false, "Enable AirPlay (UxPlay) companion alongside DLNA")
		flagNVA     = flag.Bool("nva", false, "Enable Bilibili NVA danmaku casting protocol")
		flagDryRun  = flag.Bool("dry-run", false, "Run with NoopRenderer instead of launching mpv")
		flagVersion = flag.Bool("version", false, "Print version and exit")
	)
	flag.Parse()

	if *flagVersion {
		fmt.Printf("CastDeck %s\n", server.Version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfgPath := *flagConfig
	cfgDir := ""
	if cfgPath == "" {
		dir, err := config.DefaultConfigDir()
		if err != nil {
			logger.Error("cannot resolve config directory", "err", err)
			os.Exit(1)
		}
		cfgDir = dir
		cfgPath = filepath.Join(dir, config.SettingsFile)
	} else {
		cfgDir = filepath.Dir(cfgPath)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		logger.Error("failed to load settings", "path", cfgPath, "err", err)
		os.Exit(1)
	}

	// Tee logs to a file as well so problems can be diagnosed even when the app
	// is launched from Finder/Dock (where stdout is not visible).
	if logFile, ferr := os.OpenFile(filepath.Join(cfgDir, config.RuntimeLogFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); ferr == nil {
		logger = slog.New(slog.NewTextHandler(io.MultiWriter(os.Stdout, logFile), &slog.HandlerOptions{Level: slog.LevelInfo}))
		defer logFile.Close()
	}

	if *flagPort >= 0 {
		cfg.ApplicationPort = *flagPort
	}
	if *flagName != "" {
		cfg.DLNAFriendlyName = *flagName
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := state.NewStore(cfg.PlayerDefaultVolume)

	cfgStore := config.NewStore(cfg)
	pm := pluginmgr.New(cfgDir, cfg.PluginRepoURL)
	initialBackend := buildRendererByName(cfgStore.Get().MacastRenderer, cfgStore, cfgPath, cfgDir, *flagMPV, pm, store, logger, *flagDryRun)
	rend := renderer.NewSwitchableRenderer(initialBackend)
	if err := rend.Start(ctx); err != nil {
		logger.Error("failed to start renderer", "renderer", rend.Name(), "err", err)
		os.Exit(1)
	}
	defer func() { _ = rend.Stop() }()

	nvaProxy := pluginrpc.NewNVAProxy(rend, store, logger)
	defer func() { _ = nvaProxy.Stop() }()

	httpProtocols := []protocol.HTTPProtocol{
		protocol.NewDLNAProtocol(cfgStore, server.Version, store, rend, logger),
		nvaProxy,
	}

	srv := server.New(cfgStore, cfgPath, store, rend, logger, httpProtocols...)
	srv.SetPluginManager(pm)

	var (
		reloadMu     sync.Mutex
		subCancel    context.CancelFunc
		subWG        sync.WaitGroup
		boundPort    int
		portReady    = make(chan int, 1)
		activeRendID = cfgStore.Get().MacastRenderer
	)

	reloadRuntime := func(port int) {
		reloadMu.Lock()
		defer reloadMu.Unlock()

		if subCancel != nil {
			subCancel()
			subWG.Wait()
		}

		cfg := cfgStore.Get()
		enableDLNA := shouldEnableDLNA(cfg)
		enableAirPlay := shouldEnableAirPlay(cfg, *flagAirPlay)
		enableNVA := shouldEnableNVA(cfg, *flagNVA)
		startLogin := cfg.StartAtLogin != 0
		desiredRend := cfg.MacastRenderer
		usn := cfg.USN
		blocked := slices.Clone(cfg.BlockedInterfaces)
		repoURL := cfg.PluginRepoURL

		pm.SetCatalogURL(repoURL)

		if desiredRend != activeRendID {
			nextBackend := buildRendererByName(desiredRend, cfgStore, cfgPath, cfgDir, *flagMPV, pm, store, logger, *flagDryRun)
			if err := rend.Swap(ctx, nextBackend); err != nil {
				logger.Warn("failed to swap renderer", "target", desiredRend, "err", err)
			} else {
				activeRendID = desiredRend
			}
		}

		if err := autostart.Sync(startLogin); err != nil {
			logger.Debug("autostart sync skipped", "enabled", startLogin, "err", err)
		}
		rend.ApplyLiveSettings()

		subCtx, cancel := context.WithCancel(ctx)
		subCancel = cancel

		if enableNVA {
			if _, binPath := pm.FindInstalled("bilibili"); binPath != "" {
				if err := nvaProxy.StartPlugin(subCtx, binPath, cfgPath, cfgDir); err != nil {
					logger.Warn("failed to start bilibili plugin", "err", err)
				}
			} else {
				_ = nvaProxy.Stop()
				logger.Info("bilibili plugin enabled in config but not installed on disk")
			}
		} else {
			_ = nvaProxy.Stop()
		}

		if enableDLNA {
			subWG.Add(1)
			go func() {
				defer subWG.Done()
				announcer := ssdp.NewAnnouncer(
					usn,
					fmt.Sprintf("CastDeck/%s UPnP/1.0", server.Version),
					port,
					blocked,
					logger,
				)
				if err := announcer.Start(subCtx); err != nil {
					logger.Warn("ssdp announcer stopped with error", "err", err)
				}
			}()
		}

		if enableAirPlay {
			if _, binPath := pm.FindInstalled("airplay"); binPath != "" {
				subWG.Add(1)
				go func(bin string) {
					defer subWG.Done()
					cmd := exec.CommandContext(subCtx, bin, "-config", cfgPath)
					// Stop the plugin gracefully so it can kill its uxplay child;
					// a SIGKILL here would orphan uxplay.
					cmd.Cancel = func() error {
						if cmd.Process == nil {
							return nil
						}
						if runtime.GOOS == "windows" {
							return cmd.Process.Kill()
						}
						return cmd.Process.Signal(syscall.SIGTERM)
					}
					cmd.WaitDelay = 5 * time.Second
					cmd.Stdout = os.Stdout
					cmd.Stderr = os.Stderr
					if err := cmd.Run(); err != nil && subCtx.Err() == nil {
						logger.Warn("airplay plugin stopped with error", "err", err)
					}
				}(binPath)
			} else {
				logger.Info("airplay plugin enabled in config but not installed on disk")
			}
		}
	}
	defer func() {
		reloadMu.Lock()
		if subCancel != nil {
			subCancel()
		}
		reloadMu.Unlock()
		subWG.Wait()
	}()

	srv.SetOnSettingsChanged(func() {
		p := srv.BoundPort()
		if p == 0 {
			p = boundPort
		}
		if p > 0 {
			reloadRuntime(p)
		}
		refreshTrayMenu()
	})

	srv.SetOnListen(func(p int) {
		select {
		case portReady <- p:
		default:
		}
		reloadRuntime(p)
	})

	logger.Info("starting CastDeck", "version", server.Version, "renderer", rend.Name(), "name", cfgStore.Get().DLNAFriendlyName, "config", cfgPath)
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(ctx)
	}()

	select {
	case boundPort = <-portReady:
	case err := <-errCh:
		if err != nil {
			logger.Error("server exited with error", "err", err)
			os.Exit(1)
		}
		return
	case <-ctx.Done():
		return
	}

	getTrayState := func() trayMenuState {
		cfg := cfgStore.Get()
		p := srv.BoundPort()
		if p == 0 {
			p = boundPort
		}
		ips := config.ActiveIPv4Addresses(cfg.BlockedInterfaces)
		slices.SortStableFunc(ips, func(a, b string) int {
			rank := func(ip string) int {
				switch {
				case strings.HasPrefix(ip, "192.168."):
					return 0
				case strings.HasPrefix(ip, "10."):
					return 1
				case strings.HasPrefix(ip, "172."):
					return 2
				case strings.HasPrefix(ip, "198.18."):
					return 4
				default:
					return 3
				}
			}
			return rank(a) - rank(b)
		})
		addrLine := fmt.Sprintf("127.0.0.1:%d", p)
		var addrList []string
		for _, ip := range ips {
			addrList = append(addrList, fmt.Sprintf("%s:%d", ip, p))
		}
		if len(addrList) == 1 {
			addrLine = addrList[0]
		} else if len(addrList) > 1 {
			addrLine = fmt.Sprintf("%s (+%d)", addrList[0], len(addrList)-1)
		}
		trayRenderers := []string{"MPV"}
		trayProtocols := []string{"DLNA"}
		for _, mf := range pm.ListInstalled() {
			if mf.Type == "renderer" {
				trayRenderers = append(trayRenderers, mf.Title)
			} else if mf.Type == "protocol" {
				trayProtocols = append(trayProtocols, mf.Title)
			}
		}
		return trayMenuState{
			HeaderTitle:      fmt.Sprintf("%s v%s", cfg.DLNAFriendlyName, server.Version),
			AddrLine:         addrLine,
			AddrList:         addrList,
			Language:         cfg.Language,
			IsEN:             cfg.Language == "en_US",
			ActiveRenderer:   cfg.MacastRenderer,
			Renderers:        trayRenderers,
			Protocols:        trayProtocols,
			EnabledProtocols: cfg.EnabledProtocols(),
			PlayerPosition:   cfg.PlayerPosition,
			PlayerSize:       cfg.PlayerSize,
			PlayerHW:         cfg.PlayerHW != 0,
			PlayerOntop:      cfg.PlayerOntop != 0,
			RTXVideoVSR:      cfg.RTXVideoVSR != 0,
			RTXVideoHDR:      cfg.RTXVideoHDR != 0,
			MenubarIcon:      cfg.MenubarIcon,
			StartAtLogin:     cfg.StartAtLogin != 0,
			CheckUpdate:      cfg.CheckUpdate != 0,
		}
	}

	checkForUpdates := func() {
		info, err := updater.CheckLatest(nil, server.Version)
		if err != nil {
			relURL := (&url.URL{Scheme: "https", Host: "github.com", Path: "/lemonevo/CastDeck/releases"}).String()
			showTrayAlert("检查更新失败", fmt.Sprintf("无法连接到更新服务器：%v", err), relURL)
			return
		}
		if info.HasUpdate {
			showTrayAlert(
				fmt.Sprintf("发现新版本 %s", info.LatestVersion),
				fmt.Sprintf("当前版本：%s\n最新版本：%s", info.CurrentVersion, info.LatestVersion),
				info.ReleaseURL,
			)
		} else {
			showTrayAlert(
				"当前已是最新版本",
				fmt.Sprintf("当前版本：%s（最新标签：%s）", info.CurrentVersion, info.LatestVersion),
				"",
			)
		}
	}

	handleTrayAction := func(action string) {
		p := srv.BoundPort()
		if p == 0 {
			p = boundPort
		}
		kind, val, _ := strings.Cut(action, ":")
		switch kind {
		case "copy":
			if runtime.GOOS == "darwin" {
				c := exec.Command("pbcopy")
				c.Stdin = strings.NewReader(val)
				_ = c.Run()
			}
			return
		case "action":
			switch val {
			case "stop":
				if err := rend.StopPlayback(); err != nil {
					logger.Warn("tray stop playback failed", "err", err)
				}
			case "open_config":
				_ = openDirectory(cfgDir)
			case "settings":
				u := url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", p), Path: "/", RawQuery: "page=2"}
				_ = openBrowserURL(u.String())
			case "help":
				u := url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", p), Path: "/", RawQuery: "page=4"}
				_ = openBrowserURL(u.String())
			case "check_update":
				go checkForUpdates()
			case "about":
				showTrayAlert(
					fmt.Sprintf("CastDeck %s", server.Version),
					"局域网媒体投屏接收端（Macast 的原生 Go 重写版），支持 DLNA、B 站 NVA 弹幕与 AirPlay。",
					"https://github.com/lemonevo/CastDeck",
				)
			case "quit":
				stop()
			}
			return
		}

		cfg := cfgStore.Get()
		changed := true
		switch kind {
		case "renderer":
			cfg.MacastRenderer = val
		case "protocol", "extra":
			if !cfg.SetProtocolEnabled(val, !cfg.IsProtocolEnabled(val)) {
				changed = false
			}
		case "pos":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 4 {
				cfg.PlayerPosition = n
			} else {
				changed = false
			}
		case "size":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 4 {
				cfg.PlayerSize = n
			} else {
				changed = false
			}
		case "toggle":
			switch val {
			case "hw":
				if cfg.PlayerHW != 0 {
					cfg.PlayerHW = 0
				} else {
					cfg.PlayerHW = 1
				}
			case "ontop":
				if cfg.PlayerOntop != 0 {
					cfg.PlayerOntop = 0
				} else {
					cfg.PlayerOntop = 1
				}
			case "vsr":
				if cfg.RTXVideoVSR != 0 {
					cfg.RTXVideoVSR = 0
				} else {
					cfg.RTXVideoVSR = 1
				}
			case "hdr":
				if cfg.RTXVideoHDR != 0 {
					cfg.RTXVideoHDR = 0
				} else {
					cfg.RTXVideoHDR = 1
				}
			case "autostart":
				if cfg.StartAtLogin != 0 {
					cfg.StartAtLogin = 0
				} else {
					cfg.StartAtLogin = 1
				}
			case "update":
				if cfg.CheckUpdate != 0 {
					cfg.CheckUpdate = 0
				} else {
					cfg.CheckUpdate = 1
				}
			default:
				changed = false
			}
		case "icon":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 2 {
				cfg.MenubarIcon = n
			} else {
				changed = false
			}
		case "lang":
			if val == "auto" || val == "zh_CN" || val == "en_US" {
				cfg.Language = val
			} else {
				changed = false
			}
		default:
			changed = false
		}
		if changed {
			cfgStore.Set(cfg)
			if cfgPath != "" {
				if err := config.Save(cfgPath, cfg); err != nil {
					logger.Warn("tray failed to save settings", "err", err)
				}
			}
		}
		if changed {
			reloadRuntime(p)
			refreshTrayMenu()
		}
	}

	runWithTray(ctx, getTrayState, handleTrayAction)
	stop()
	if err := <-errCh; err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
	logger.Info("CastDeck stopped cleanly")
}
