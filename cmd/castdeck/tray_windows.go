//go:build windows

package main

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"castdeck/internal/procutil"
	"castdeck/internal/server"
)

var (
	user32                        = syscall.NewLazyDLL("user32.dll")
	shell32                       = syscall.NewLazyDLL("shell32.dll")
	kernel32                      = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleHandleW          = kernel32.NewProc("GetModuleHandleW")
	procLoadLibraryW              = kernel32.NewProc("LoadLibraryW")
	procGetProcAddress            = kernel32.NewProc("GetProcAddress")
	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procPostMessageW              = user32.NewProc("PostMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procLoadIconW                 = user32.NewProc("LoadIconW")
	procDestroyIcon               = user32.NewProc("DestroyIcon")
	procCreateIconFromResourceEx  = user32.NewProc("CreateIconFromResourceEx")
	procCreatePopupMenu           = user32.NewProc("CreatePopupMenu")
	procDestroyMenu               = user32.NewProc("DestroyMenu")
	procAppendMenuW               = user32.NewProc("AppendMenuW")
	procCheckMenuRadioItem        = user32.NewProc("CheckMenuRadioItem")
	procSetMenuDefaultItem        = user32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu            = user32.NewProc("TrackPopupMenu")
	procSetForegroundWnd          = user32.NewProc("SetForegroundWindow")
	procGetCursorPos              = user32.NewProc("GetCursorPos")
	procMessageBoxW               = user32.NewProc("MessageBoxW")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procShellNotifyIconW          = shell32.NewProc("Shell_NotifyIconW")
)

const (
	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmApp            = 0x8000
	wmTrayCallback   = wmApp + 1
	wmTrayRefreshTip = wmApp + 2

	nimAdd     = 0x00000000
	nimModify  = 0x00000001
	nimDelete  = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfChecked   = 0x00000008
	mfPopup     = 0x00000010
	mfSeparator = 0x00000800
	mfByCommand = 0x00000000

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	idiApplication = 32512
	lrDefaultColor = 0x00000000
	mbOK           = 0x00000000
	mbYesNo        = 0x00000004
	mbIconInfo     = 0x00000040
	idYes          = 6

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
}

type point struct {
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

var (
	winTrayMu          sync.RWMutex
	winTrayStateGetter func() trayMenuState
	winTrayOnAction    func(string)
	winTrayHwnd        uintptr
	uxFlushMenuThemes  uintptr
)

// enableWindowsModernTheme enables Per-Monitor V2 DPI awareness (crisp fonts at
// 125%/150%/200% scaling) and opts Win32 popup menus into native Windows 10/11
// dark & light theme styling via uxtheme.dll ordinals 135 & 136.
func enableWindowsModernTheme() {
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarenessContextPerMonitorAwareV2)
	}
	uxName, _ := syscall.UTF16PtrFromString("uxtheme.dll")
	hMod, _, _ := procLoadLibraryW.Call(uintptr(unsafe.Pointer(uxName)))
	if hMod == 0 {
		return
	}
	// Ordinal 135: SetPreferredAppMode(AllowDark = 1)
	if setMode, _, _ := procGetProcAddress.Call(hMod, uintptr(135)); setMode != 0 {
		_, _, _ = syscall.SyscallN(setMode, 1)
	}
	// Ordinal 136: FlushMenuThemes()
	if flush, _, _ := procGetProcAddress.Call(hMod, uintptr(136)); flush != 0 {
		uxFlushMenuThemes = flush
		_, _, _ = syscall.SyscallN(flush)
	}
}

func loadCastDeckIcon() (uintptr, bool) {
	pngBytes := server.EmbeddedAsset("icon.png")
	if len(pngBytes) > 0 && procCreateIconFromResourceEx.Find() == nil {
		hIcon, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&pngBytes[0])),
			uintptr(len(pngBytes)),
			1,          // fIcon = TRUE
			0x00030000, // dwVer
			0,          // cxDesired (default system tray size)
			0,          // cyDesired
			lrDefaultColor,
		)
		if hIcon != 0 {
			return hIcon, true
		}
	}
	hIcon, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return hIcon, false
}

// NOTIFYICONDATAW.szTip holds at most 127 UTF-16 code units + NUL.
func formatWinTooltip(st trayMenuState) string { return formatTrayTooltip(st, "\n", 120) }

func updateWinTrayTooltip(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	winTrayMu.RLock()
	getter := winTrayStateGetter
	winTrayMu.RUnlock()
	var st trayMenuState
	if getter != nil {
		st = getter()
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifTip
	tipUTF16, _ := syscall.UTF16FromString(formatWinTooltip(st))
	copy(nid.szTip[:], tipUTF16)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func refreshTrayMenu() {
	winTrayMu.RLock()
	hwnd := winTrayHwnd
	winTrayMu.RUnlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmTrayRefreshTip, 0, 0)
	}
}

func showTrayAlert(title, message, openURL string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	if strings.TrimSpace(openURL) != "" {
		fullMsg := message + "\n\n是否前往浏览器打开？\n" + openURL
		mPtr, _ := syscall.UTF16PtrFromString(fullMsg)
		ret, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbYesNo|mbIconInfo)
		if ret == idYes {
			_ = procutil.OpenURL(openURL)
		}
		return
	}
	mPtr, _ := syscall.UTF16PtrFromString(message)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOK|mbIconInfo)
}

func runWithTray(
	ctx context.Context,
	stateGetter func() trayMenuState,
	onAction func(action string),
) {
	runtime.LockOSThread()
	enableWindowsModernTheme()

	winTrayMu.Lock()
	winTrayStateGetter = stateGetter
	winTrayOnAction = onAction
	winTrayMu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("CastDeckTrayClass")
	hIcon, ownIcon := loadCastDeckIcon()
	if ownIcon {
		defer procDestroyIcon.Call(hIcon)
	}

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(winTrayWndProc),
		hInstance:     hInst,
		hIcon:         hIcon,
		hIconSm:       hIcon,
		lpszClassName: clsName,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(clsName)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		<-ctx.Done()
		return
	}
	winTrayMu.Lock()
	winTrayHwnd = hwnd
	winTrayMu.Unlock()

	var initialState trayMenuState
	if stateGetter != nil {
		initialState = stateGetter()
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = hIcon
	tipUTF16, _ := syscall.UTF16FromString(formatWinTooltip(initialState))
	copy(nid.szTip[:], tipUTF16)
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

	go func() {
		<-ctx.Done()
		_, _, _ = procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}()

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func winTrayWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmTrayCallback:
		switch lParam {
		case wmRButtonUp, wmLButtonUp:
			showWinContextMenu(hwnd)
		case wmLButtonDblClk:
			winTrayMu.RLock()
			fn := winTrayOnAction
			winTrayMu.RUnlock()
			if fn != nil {
				go fn("action:settings")
			}
		}
		return 0
	case wmTrayRefreshTip:
		updateWinTrayTooltip(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

type winMenuBuilder struct {
	nextID  uint32
	actions map[uint32]string
}

func newWinMenuBuilder() *winMenuBuilder {
	return &winMenuBuilder{
		nextID:  1000,
		actions: make(map[uint32]string),
	}
}

func (b *winMenuBuilder) allocID(action string) uint32 {
	id := b.nextID
	b.nextID++
	if action != "" {
		b.actions[id] = action
	}
	return id
}

func (b *winMenuBuilder) appendAction(menu uintptr, label, action string, checked, disabled bool) uint32 {
	id := b.allocID(action)
	flags := uintptr(mfString)
	if checked {
		flags |= mfChecked
	}
	if disabled {
		flags |= mfDisabled | mfGrayed
	}
	p, _ := syscall.UTF16PtrFromString(label)
	_, _, _ = procAppendMenuW.Call(menu, flags, uintptr(id), uintptr(unsafe.Pointer(p)))
	return id
}

func (b *winMenuBuilder) appendRadioGroup(menu uintptr, items []struct{ label, action string }, selectedIdx int) {
	if len(items) == 0 {
		return
	}
	var firstID, lastID, selectedID uint32
	for i, it := range items {
		id := b.appendAction(menu, it.label, it.action, false, false)
		if i == 0 {
			firstID = id
		}
		lastID = id
		if i == selectedIdx {
			selectedID = id
		}
	}
	if selectedID != 0 {
		_, _, _ = procCheckMenuRadioItem.Call(menu, uintptr(firstID), uintptr(lastID), uintptr(selectedID), mfByCommand)
	}
}

func (b *winMenuBuilder) appendSeparator(menu uintptr) {
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
}

func (b *winMenuBuilder) appendSubmenu(parent, sub uintptr, label string) {
	p, _ := syscall.UTF16PtrFromString(label)
	_, _, _ = procAppendMenuW.Call(parent, mfPopup, sub, uintptr(unsafe.Pointer(p)))
}

func showWinContextMenu(hwnd uintptr) {
	if uxFlushMenuThemes != 0 {
		_, _, _ = syscall.SyscallN(uxFlushMenuThemes)
	}

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	// Destroying the root HMENU automatically destroys all attached submenus.
	defer procDestroyMenu.Call(hMenu)

	winTrayMu.RLock()
	getter := winTrayStateGetter
	onAction := winTrayOnAction
	winTrayMu.RUnlock()

	var st trayMenuState
	if getter != nil {
		st = getter()
	}
	isEN := st.IsEN
	mb := newWinMenuBuilder()

	// Top-level structure mirrors macOS menu (关于 | 检查更新 / 设置 | 更多 | 投屏 / 播放 | 退出)
	// with Windows-native styling (bold default item, cascading submenus, radio indicators, RTX Video).
	mb.appendAction(hMenu, tr(isEN, "关于 CastDeck", "About CastDeck"), "action:about", false, false)
	mb.appendSeparator(hMenu)
	mb.appendAction(hMenu, tr(isEN, "检查更新", "Check for Updates"), "action:check_update", false, false)
	settingsID := mb.appendAction(hMenu, tr(isEN, "设置", "Settings"), "action:settings", false, false)
	_, _, _ = procSetMenuDefaultItem.Call(hMenu, uintptr(settingsID), 0)
	mb.appendSeparator(hMenu)

	// 更多 (More)
	moreSub, _, _ := procCreatePopupMenu.Call()
	langSub, _, _ := procCreatePopupMenu.Call()
	curLang := st.Language
	if curLang == "" {
		curLang = "auto"
	}
	langItems := []struct{ label, action string }{
		{tr(isEN, "自动", "Auto"), "lang:auto"},
		{"简体中文", "lang:zh_CN"},
		{"English", "lang:en_US"},
	}
	langIdx := 0
	if curLang == "zh_CN" {
		langIdx = 1
	} else if curLang == "en_US" {
		langIdx = 2
	}
	mb.appendRadioGroup(langSub, langItems, langIdx)
	mb.appendSubmenu(moreSub, langSub, tr(isEN, "语言", "Language"))
	mb.appendSeparator(moreSub)
	mb.appendAction(moreSub, tr(isEN, "开机自启", "Start at Login"), "toggle:autostart", st.StartAtLogin, false)
	mb.appendSeparator(moreSub)
	mb.appendAction(moreSub, tr(isEN, "打开配置目录", "Open Config Directory"), "action:open_config", false, false)
	mb.appendAction(moreSub, tr(isEN, "帮助", "Help"), "action:help", false, false)
	mb.appendSubmenu(hMenu, moreSub, tr(isEN, "更多", "More"))
	mb.appendSeparator(hMenu)

	// 投屏 (Cast): protocols + local LAN IP(s)
	castSub, _, _ := procCreatePopupMenu.Call()
	protocols := st.Protocols
	if len(protocols) == 0 {
		protocols = []string{"DLNA"}
	}
	enabledCount := len(st.EnabledProtocols)
	for _, p := range protocols {
		enabled := slices.Contains(st.EnabledProtocols, p)
		// Keep at least one protocol enabled.
		disabled := enabled && enabledCount <= 1
		mb.appendAction(castSub, p, "protocol:"+p, enabled, disabled)
	}
	if strings.TrimSpace(st.AddrLine) != "" {
		mb.appendSeparator(castSub)
		if len(st.AddrList) > 1 {
			addrSub, _, _ := procCreatePopupMenu.Call()
			for _, addr := range st.AddrList {
				mb.appendAction(addrSub, addr, "copy:"+addr, false, false)
			}
			mb.appendSubmenu(castSub, addrSub, st.AddrLine)
		} else {
			mb.appendAction(castSub, st.AddrLine, "copy:"+st.AddrLine, false, false)
		}
	}
	mb.appendSubmenu(hMenu, castSub, tr(isEN, "投屏", "Cast"))

	// 播放 (Play): stop | renderers | window position / size | hwdec / ontop | RTX Video VSR / HDR
	playSub, _, _ := procCreatePopupMenu.Call()
	mb.appendAction(playSub, tr(isEN, "停止播放", "Stop Playback"), "action:stop", false, false)
	mb.appendSeparator(playSub)

	renderers := st.Renderers
	if len(renderers) == 0 {
		renderers = []string{"MPV"}
	}
	rendItems := make([]struct{ label, action string }, 0, len(renderers))
	rendIdx := 0
	for i, r := range renderers {
		rendItems = append(rendItems, struct{ label, action string }{r, "renderer:" + r})
		if r == st.ActiveRenderer {
			rendIdx = i
		}
	}
	mb.appendRadioGroup(playSub, rendItems, rendIdx)
	mb.appendSeparator(playSub)

	posSub, _, _ := procCreatePopupMenu.Call()
	posLabels := trayPosLabels(isEN)
	posItems := make([]struct{ label, action string }, len(posLabels))
	for i, lbl := range posLabels {
		posItems[i] = struct{ label, action string }{lbl, "pos:" + strconv.Itoa(i)}
	}
	mb.appendRadioGroup(posSub, posItems, st.PlayerPosition)
	mb.appendSubmenu(playSub, posSub, tr(isEN, "窗口位置", "Window Position"))

	sizeSub, _, _ := procCreatePopupMenu.Call()
	sizeLabels := traySizeLabels(isEN)
	sizeItems := make([]struct{ label, action string }, len(sizeLabels))
	for i, lbl := range sizeLabels {
		sizeItems[i] = struct{ label, action string }{lbl, "size:" + strconv.Itoa(i)}
	}
	mb.appendRadioGroup(sizeSub, sizeItems, st.PlayerSize)
	mb.appendSubmenu(playSub, sizeSub, tr(isEN, "窗口大小", "Window Size"))
	mb.appendSeparator(playSub)

	mb.appendAction(playSub, tr(isEN, "硬件解码", "Hardware Decoding"), "toggle:hw", st.PlayerHW, false)
	mb.appendAction(playSub, tr(isEN, "窗口置顶", "Always on Top"), "toggle:ontop", st.PlayerOntop, false)
	mb.appendSeparator(playSub)
	mb.appendAction(playSub, "RTX Video VSR", "toggle:vsr", st.RTXVideoVSR, false)
	mb.appendAction(playSub, "RTX Video HDR", "toggle:hdr", st.RTXVideoHDR, false)
	mb.appendSubmenu(hMenu, playSub, tr(isEN, "播放", "Play"))

	mb.appendSeparator(hMenu)
	mb.appendAction(hMenu, tr(isEN, "退出 CastDeck", "Quit CastDeck"), "action:quit", false, false)

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWnd.Call(hwnd)
	cmdID, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmBottomAlign|tpmReturnCmd|tpmNoNotify,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	// Per Microsoft docs, posting WM_NULL ensures the tray menu dismisses reliably on focus loss.
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)

	if cmdID != 0 && onAction != nil {
		if action, ok := mb.actions[uint32(cmdID)]; ok && action != "" {
			go onAction(action)
		}
	}
}
