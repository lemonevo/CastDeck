//go:build darwin && cgo

package main

/*
#cgo darwin CFLAGS: -x objective-c -fobjc-arc
#cgo darwin LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "tray_darwin.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"
	"unsafe"

	"castdeck/internal/server"
)

func init() {
	runtime.LockOSThread()
}

var (
	trayMu          sync.RWMutex
	trayOnAction    func(action string)
	trayStateGetter func() trayMenuState
)

//export goTrayAction
func goTrayAction(cAction *C.char) {
	if cAction == nil {
		return
	}
	action := C.GoString(cAction)
	trayMu.RLock()
	fn := trayOnAction
	trayMu.RUnlock()
	if fn != nil {
		go fn(action)
	}
}

func refreshTrayMenu() {
	trayMu.RLock()
	getter := trayStateGetter
	trayMu.RUnlock()
	if getter == nil {
		return
	}
	raw, err := json.Marshal(getter())
	if err != nil {
		return
	}
	cJSON := C.CString(string(raw))
	defer C.free(unsafe.Pointer(cJSON))
	C.macastTrayUpdate(cJSON)
}

func showTrayAlert(title, message, openURL string) {
	cTitle := C.CString(title)
	cMsg := C.CString(message)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))

	var cURL *C.char
	if openURL != "" {
		cURL = C.CString(openURL)
		defer C.free(unsafe.Pointer(cURL))
	}
	C.macastTrayAlert(cTitle, cMsg, cURL)
}

func runWithTray(
	ctx context.Context,
	stateGetter func() trayMenuState,
	onAction func(action string),
) {
	trayMu.Lock()
	trayStateGetter = stateGetter
	trayOnAction = onAction
	trayMu.Unlock()

	go func() {
		<-ctx.Done()
		C.macastTrayStop()
	}()

	raw, _ := json.Marshal(stateGetter())
	cJSON := C.CString(string(raw))
	defer C.free(unsafe.Pointer(cJSON))

	icon := server.EmbeddedAsset("icon.png")
	var iconPtr unsafe.Pointer
	var iconLen C.size_t
	if len(icon) > 0 {
		iconPtr = C.CBytes(icon)
		defer C.free(iconPtr)
		iconLen = C.size_t(len(icon))
	}

	C.macastTrayRun(iconPtr, iconLen, cJSON)
}
