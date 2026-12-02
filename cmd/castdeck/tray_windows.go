//go:build windows

package main

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	shell32              = syscall.NewLazyDLL("shell32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procLoadIconW        = user32.NewProc("LoadIconW")
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procAppendMenuW      = user32.NewProc("AppendMenuW")
	procTrackPopupMenu   = user32.NewProc("TrackPopupMenu")
	procSetForegroundWnd = user32.NewProc("SetForegroundWindow")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procMessageBoxW      = user32.NewProc("MessageBoxW")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
)

const (
	wmApp            = 0x8000
	wmTrayCallback   = wmApp + 1
	wmCommand        = 0x0111
	wmDestroy        = 0x0002
	wmLButtonUp      = 0x0202
	wmRButtonUp      = 0x0205
	nimAdd           = 0x00000000
	nimDelete        = 0x00000002
	nifMessage       = 0x00000001
	nifIcon          = 0x00000002
	nifTip           = 0x00000004
	mfString         = 0x00000000
	mfChecked        = 0x00000008
	mfSeparator      = 0x00000800
	tpmRightButton   = 0x0002
	tpmBottomAlign   = 0x0020
	idiApplication   = 32512
	mbOK             = 0x00000000
	mbIconInfo       = 0x00000040
	idCmdSettings    = 1001
	idCmdStop        = 1002
	idCmdAutostart   = 1003
	idCmdCheckUpdate = 1004
	idCmdQuit        = 1005
	idCmdRTXVSR      = 1006
	idCmdRTXHDR      = 1007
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
)

func refreshTrayMenu() {}

func showTrayAlert(title, message, _ string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(message)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOK|mbIconInfo)
}

func runWithTray(
	ctx context.Context,
	stateGetter func() trayMenuState,
	onAction func(action string),
) {
	runtime.LockOSThread()
	winTrayMu.Lock()
	winTrayStateGetter = stateGetter
	winTrayOnAction = onAction
	winTrayMu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("CastDeckTrayClass")
	hIcon, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))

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

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = hIcon
	tipUTF16, _ := syscall.UTF16FromString("CastDeck")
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
		if lParam == wmRButtonUp || lParam == wmLButtonUp {
			showWinContextMenu(hwnd)
		}
		return 0
	case wmCommand:
		winTrayMu.RLock()
		fn := winTrayOnAction
		winTrayMu.RUnlock()
		if fn != nil {
			switch uint32(wParam & 0xffff) {
			case idCmdSettings:
				go fn("action:settings")
			case idCmdStop:
				go fn("action:stop")
			case idCmdRTXVSR:
				go fn("toggle:vsr")
			case idCmdRTXHDR:
				go fn("toggle:hdr")
			case idCmdAutostart:
				go fn("toggle:autostart")
			case idCmdCheckUpdate:
				go fn("action:check_update")
			case idCmdQuit:
				go fn("action:quit")
			}
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

func showWinContextMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	winTrayMu.RLock()
	getter := winTrayStateGetter
	winTrayMu.RUnlock()
	var st trayMenuState
	if getter != nil {
		st = getter()
	}

	appendMenu := func(flags uintptr, id uintptr, label string) {
		p, _ := syscall.UTF16PtrFromString(label)
		_, _, _ = procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(p)))
	}
	appendToggle := func(id uintptr, label string, checked bool) {
		f := uintptr(mfString)
		if checked {
			f |= mfChecked
		}
		appendMenu(f, id, label)
	}
	appendMenu(mfString, idCmdSettings, "高级设置 / 打开设置台")
	appendMenu(mfString, idCmdStop, "停止播放")
	_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendToggle(idCmdRTXVSR, "RTX Video VSR", st.RTXVideoVSR)
	appendToggle(idCmdRTXHDR, "RTX Video HDR", st.RTXVideoHDR)
	_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendToggle(idCmdAutostart, "开机自启", st.StartAtLogin)
	appendMenu(mfString, idCmdCheckUpdate, "检查更新")
	_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	appendMenu(mfString, idCmdQuit, "退出 CastDeck")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWnd.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(hMenu, tpmRightButton|tpmBottomAlign, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
}
