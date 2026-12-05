//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"

	"fyne.io/systray"

	"castdeck/internal/procutil"
	"castdeck/internal/server"
)

var (
	linuxTrayMu        sync.RWMutex
	linuxTrayRefreshCh chan struct{}
)

func hasLinuxDesktopTray() bool {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	_, err := os.Stat(fmt.Sprintf("/run/user/%d/bus", os.Getuid()))
	return err == nil
}

func refreshTrayMenu() {
	linuxTrayMu.RLock()
	ch := linuxTrayRefreshCh
	linuxTrayMu.RUnlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func showTrayAlert(title, message, openURL string) {
	if p, err := exec.LookPath("notify-send"); err == nil {
		_ = procutil.StartDetached(exec.Command(p, "-a", "CastDeck", "-i", "castdeck", title, message))
	}
	if strings.TrimSpace(openURL) != "" {
		_ = procutil.OpenURL(openURL)
	}
}

func runWithTray(
	ctx context.Context,
	stateGetter func() trayMenuState,
	onAction func(action string),
) {
	if !hasLinuxDesktopTray() {
		<-ctx.Done()
		return
	}

	refreshCh := make(chan struct{}, 1)
	linuxTrayMu.Lock()
	linuxTrayRefreshCh = refreshCh
	linuxTrayMu.Unlock()

	var (
		menuMu     sync.Mutex
		menuCancel context.CancelFunc
	)

	stopMenuWatchers := func() {
		menuMu.Lock()
		if menuCancel != nil {
			menuCancel()
			menuCancel = nil
		}
		menuMu.Unlock()
	}

	rebuild := func() {
		stopMenuWatchers()
		systray.ResetMenu()

		var st trayMenuState
		if stateGetter != nil {
			st = stateGetter()
		}
		systray.SetTooltip(formatTrayTooltip(st, " - ", 0))

		menuCtx, cancel := context.WithCancel(ctx)
		menuMu.Lock()
		menuCancel = cancel
		menuMu.Unlock()

		buildLinuxTrayMenu(menuCtx, st, onAction)
	}

	onReady := func() {
		if iconBytes := server.EmbeddedAsset("icon.png"); len(iconBytes) > 0 {
			systray.SetIcon(iconBytes)
		}
		systray.SetTitle("")
		rebuild()

		go func() {
			for {
				select {
				case <-ctx.Done():
					stopMenuWatchers()
					systray.Quit()
					return
				case <-refreshCh:
					rebuild()
				}
			}
		}()
	}

	onExit := func() {
		stopMenuWatchers()
		linuxTrayMu.Lock()
		linuxTrayRefreshCh = nil
		linuxTrayMu.Unlock()
	}

	systray.Run(onReady, onExit)
}

func bindLinuxMenuItem(ctx context.Context, item *systray.MenuItem, action string, onAction func(string)) {
	if item == nil || action == "" || onAction == nil {
		return
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-item.ClickedCh:
				if !ok {
					return
				}
				onAction(action)
			}
		}
	}()
}

func buildLinuxTrayMenu(ctx context.Context, st trayMenuState, onAction func(string)) {
	isEN := st.IsEN

	bindLinuxMenuItem(ctx, systray.AddMenuItem(tr(isEN, "关于 CastDeck", "About CastDeck"), ""), "action:about", onAction)
	systray.AddSeparator()
	bindLinuxMenuItem(ctx, systray.AddMenuItem(tr(isEN, "检查更新", "Check for Updates"), ""), "action:check_update", onAction)
	bindLinuxMenuItem(ctx, systray.AddMenuItem(tr(isEN, "设置", "Settings"), ""), "action:settings", onAction)
	systray.AddSeparator()

	// More
	moreSub := systray.AddMenuItem(tr(isEN, "更多", "More"), "")
	langSub := moreSub.AddSubMenuItem(tr(isEN, "语言", "Language"), "")
	curLang := st.Language
	if curLang == "" {
		curLang = "auto"
	}
	bindLinuxMenuItem(ctx, langSub.AddSubMenuItemCheckbox(tr(isEN, "自动", "Auto"), "", curLang == "auto"), "lang:auto", onAction)
	bindLinuxMenuItem(ctx, langSub.AddSubMenuItemCheckbox("简体中文", "", curLang == "zh_CN"), "lang:zh_CN", onAction)
	bindLinuxMenuItem(ctx, langSub.AddSubMenuItemCheckbox("English", "", curLang == "en_US"), "lang:en_US", onAction)
	moreSub.AddSeparator()
	bindLinuxMenuItem(ctx, moreSub.AddSubMenuItemCheckbox(tr(isEN, "开机自启", "Start at Login"), "", st.StartAtLogin), "toggle:autostart", onAction)
	moreSub.AddSeparator()
	bindLinuxMenuItem(ctx, moreSub.AddSubMenuItem(tr(isEN, "打开配置目录", "Open Config Directory"), ""), "action:open_config", onAction)
	bindLinuxMenuItem(ctx, moreSub.AddSubMenuItem(tr(isEN, "帮助", "Help"), ""), "action:help", onAction)
	systray.AddSeparator()

	// Cast
	castSub := systray.AddMenuItem(tr(isEN, "投屏", "Cast"), "")
	protocols := st.Protocols
	if len(protocols) == 0 {
		protocols = []string{"DLNA"}
	}
	enabledCount := len(st.EnabledProtocols)
	for _, p := range protocols {
		enabled := slices.Contains(st.EnabledProtocols, p)
		item := castSub.AddSubMenuItemCheckbox(p, "", enabled)
		if enabled && enabledCount <= 1 {
			item.Disable()
		}
		bindLinuxMenuItem(ctx, item, "protocol:"+p, onAction)
	}
	if strings.TrimSpace(st.AddrLine) != "" {
		castSub.AddSeparator()
		if len(st.AddrList) > 1 {
			addrSub := castSub.AddSubMenuItem(st.AddrLine, "")
			for _, addr := range st.AddrList {
				bindLinuxMenuItem(ctx, addrSub.AddSubMenuItem(addr, ""), "copy:"+addr, onAction)
			}
		} else {
			bindLinuxMenuItem(ctx, castSub.AddSubMenuItem(st.AddrLine, ""), "copy:"+st.AddrLine, onAction)
		}
	}

	// Play
	playSub := systray.AddMenuItem(tr(isEN, "播放", "Play"), "")
	bindLinuxMenuItem(ctx, playSub.AddSubMenuItem(tr(isEN, "停止播放", "Stop Playback"), ""), "action:stop", onAction)
	playSub.AddSeparator()

	renderers := st.Renderers
	if len(renderers) == 0 {
		renderers = []string{"MPV"}
	}
	for _, r := range renderers {
		bindLinuxMenuItem(ctx, playSub.AddSubMenuItemCheckbox(r, "", r == st.ActiveRenderer), "renderer:"+r, onAction)
	}
	playSub.AddSeparator()

	posSub := playSub.AddSubMenuItem(tr(isEN, "窗口位置", "Window Position"), "")
	for i, lbl := range trayPosLabels(isEN) {
		bindLinuxMenuItem(ctx, posSub.AddSubMenuItemCheckbox(lbl, "", i == st.PlayerPosition), "pos:"+strconv.Itoa(i), onAction)
	}

	sizeSub := playSub.AddSubMenuItem(tr(isEN, "窗口大小", "Window Size"), "")
	for i, lbl := range traySizeLabels(isEN) {
		bindLinuxMenuItem(ctx, sizeSub.AddSubMenuItemCheckbox(lbl, "", i == st.PlayerSize), "size:"+strconv.Itoa(i), onAction)
	}
	playSub.AddSeparator()

	bindLinuxMenuItem(ctx, playSub.AddSubMenuItemCheckbox(tr(isEN, "硬件解码", "Hardware Decoding"), "", st.PlayerHW), "toggle:hw", onAction)
	bindLinuxMenuItem(ctx, playSub.AddSubMenuItemCheckbox(tr(isEN, "窗口置顶", "Always on Top"), "", st.PlayerOntop), "toggle:ontop", onAction)

	systray.AddSeparator()
	bindLinuxMenuItem(ctx, systray.AddMenuItem(tr(isEN, "退出 CastDeck", "Quit CastDeck"), ""), "action:quit", onAction)
}
